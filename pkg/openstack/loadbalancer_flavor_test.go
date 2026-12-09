/*
Copyright 2026 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package openstack

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	cpoerrors "k8s.io/cloud-provider-openstack/pkg/util/errors"
	openstackutil "k8s.io/cloud-provider-openstack/pkg/util/openstack"
)

func TestLbaasV2_getFlavorID(t *testing.T) {
	const (
		configID = "config-flavor-id"
		smallID  = "small-flavor-id"
	)

	tests := []struct {
		name        string
		annotations map[string]string
		configID    string
		want        string
		wantErr     error
		wantLookups int
	}{
		{
			name: "no annotation and no cloud config flavor",
			want: "",
		},
		{
			name:     "cloud config flavor-id is used without annotations",
			configID: configID,
			want:     configID,
		},
		{
			name:        "flavor-id annotation overrides cloud config",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorID: "annotation-flavor-id"},
			configID:    configID,
			want:        "annotation-flavor-id",
		},
		{
			name:        "empty flavor-id annotation overrides cloud config",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorID: ""},
			configID:    configID,
			want:        "",
		},
		{
			name: "flavor-id annotation takes precedence over flavor-name without a lookup",
			annotations: map[string]string{
				ServiceAnnotationLoadBalancerFlavorID:   "annotation-flavor-id",
				ServiceAnnotationLoadBalancerFlavorName: "small",
			},
			want: "annotation-flavor-id",
		},
		{
			name: "empty flavor-id annotation takes precedence over flavor-name",
			annotations: map[string]string{
				ServiceAnnotationLoadBalancerFlavorID:   "",
				ServiceAnnotationLoadBalancerFlavorName: "small",
			},
			want: "",
		},
		{
			name:        "flavor-name is resolved to the flavor id",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorName: "small"},
			want:        smallID,
			wantLookups: 1,
		},
		{
			name:        "flavor-name overrides cloud config",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorName: "small"},
			configID:    configID,
			want:        smallID,
			wantLookups: 1,
		},
		{
			name:        "empty flavor-name falls back to cloud config without a lookup",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorName: ""},
			configID:    configID,
			want:        configID,
		},
		{
			name:        "unknown flavor-name fails instead of using the cloud config flavor",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorName: "unknown"},
			configID:    configID,
			wantErr:     cpoerrors.ErrNotFound,
			wantLookups: 1,
		},
		{
			name:        "ambiguous flavor-name fails",
			annotations: map[string]string{ServiceAnnotationLoadBalancerFlavorName: "duplicate"},
			wantErr:     cpoerrors.ErrMultipleResults,
			wantLookups: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookups := 0
			mux := http.NewServeMux()
			mux.HandleFunc("GET /v2.0/lbaas/flavors", func(w http.ResponseWriter, r *http.Request) {
				lookups++
				var flavors string
				switch r.URL.Query().Get("name") {
				case "small":
					flavors = fmt.Sprintf(`{"id": %q, "name": "small", "enabled": true}`, smallID)
				case "duplicate":
					flavors = `{"id": "id-1", "name": "duplicate"}, {"id": "id-2", "name": "duplicate"}`
				}
				_, _ = fmt.Fprintf(w, `{"flavors": [%s]}`, flavors)
			})
			client := newFakeOctavia(t, mux)

			lbaas := &LbaasV2{LoadBalancer{
				lb:   client,
				opts: LoadBalancerOpts{FlavorID: tt.configID},
			}}
			service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Annotations: tt.annotations}}

			got, err := lbaas.getFlavorID(context.TODO(), service)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantLookups, lookups, "number of flavor lookups")
		})
	}
}

func TestGetFlavorIDByName(t *testing.T) {
	tests := []struct {
		name     string
		response string
		status   int
		want     string
		wantErr  error
		anyErr   bool
	}{
		{
			name:     "one flavor matches",
			response: `{"flavors": [{"id": "flavor-id", "name": "small", "enabled": true}]}`,
			status:   http.StatusOK,
			want:     "flavor-id",
		},
		{
			name:     "no flavor matches",
			response: `{"flavors": []}`,
			status:   http.StatusOK,
			wantErr:  cpoerrors.ErrNotFound,
		},
		{
			name:     "multiple flavors match",
			response: `{"flavors": [{"id": "id-1", "name": "small"}, {"id": "id-2", "name": "small"}]}`,
			status:   http.StatusOK,
			wantErr:  cpoerrors.ErrMultipleResults,
		},
		{
			name:     "API error is returned and is not reported as not found",
			response: `{"faultstring": "internal error"}`,
			status:   http.StatusInternalServerError,
			anyErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotName string
			mux := http.NewServeMux()
			mux.HandleFunc("GET /v2.0/lbaas/flavors", func(w http.ResponseWriter, r *http.Request) {
				gotName = r.URL.Query().Get("name")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.response))
			})
			client := newFakeOctavia(t, mux)

			got, err := openstackutil.GetFlavorIDByName(context.TODO(), client, "small")

			assert.Equal(t, "small", gotName, "the flavor name must be sent as a filter")
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			case tt.anyErr:
				require.Error(t, err)
				assert.NotErrorIs(t, err, cpoerrors.ErrNotFound)
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
