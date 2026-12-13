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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
)

func TestEnsureListenerUpdatesCertificates(t *testing.T) {
	tests := []struct {
		name       string
		secretRefs []string
		expected   map[string]interface{}
	}{
		{name: "unchanged", secretRefs: []string{"http://b/secrets/a", "http://b/secrets/b"}},
		{
			name:       "renewed",
			secretRefs: []string{"http://b/secrets/c", "http://b/secrets/b"},
			expected: map[string]interface{}{
				"default_tls_container_ref": "http://b/secrets/c",
				"sni_container_refs":        []interface{}{"http://b/secrets/c", "http://b/secrets/b"},
			},
		},
		{
			name:       "only SNI certificate renewed",
			secretRefs: []string{"http://b/secrets/a", "http://b/secrets/c"},
			expected: map[string]interface{}{
				"default_tls_container_ref": "http://b/secrets/a",
				"sni_container_refs":        []interface{}{"http://b/secrets/a", "http://b/secrets/c"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var updated map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				listener := `{"id": "l1", "name": "test", "protocol": "TERMINATED_HTTPS",
					"default_tls_container_ref": "http://b/secrets/a",
					"sni_container_refs": ["http://b/secrets/b", "http://b/secrets/a"]}`
				switch {
				case r.Method == http.MethodPut:
					var body map[string]map[string]interface{}
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					updated = body["listener"]
					_, _ = fmt.Fprintf(w, `{"listener": %s}`, listener)
				case r.URL.Path == "/v2.0/lbaas/listeners":
					_, _ = fmt.Fprintf(w, `{"listeners": [%s]}`, listener)
				default:
					_, _ = fmt.Fprint(w, `{"loadbalancer": {"id": "lb1", "provisioning_status": "ACTIVE"}}`)
				}
			}))
			defer server.Close()

			os := &OpenStack{Octavia: &gophercloud.ServiceClient{
				ProviderClient: &gophercloud.ProviderClient{},
				Endpoint:       server.URL + "/",
				ResourceBase:   server.URL + "/v2.0/",
			}}
			_, err := os.EnsureListener(context.TODO(), "test", "lb1", tt.secretRefs, nil, nil, nil, nil, nil)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected, updated)
		})
	}
}
