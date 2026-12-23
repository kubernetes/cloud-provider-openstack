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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testLBID       = "lb-id"
	testListenerID = "listener-id"
)

// newFakeOctavia serves an existing listener with the given member data
// timeout and all other timeouts set to 0, and records the body of any
// listener update. Octavia uses nonzero defaults for these timeouts, and the
// bug only shows when the listener's member connect or member data timeout
// is 0.
func newFakeOctavia(t *testing.T, listenerMemberData int, updates *[]map[string]any) *OpenStack {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /lbaas/listeners", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"listeners": [{"id": %q, "name": "listener", "timeout_member_data": %d}]}`,
			testListenerID, listenerMemberData)
	})
	mux.HandleFunc("PUT /lbaas/listeners/"+testListenerID, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading update body: %v", err)
		}
		var update struct {
			Listener map[string]any `json:"listener"`
		}
		if err := json.Unmarshal(body, &update); err != nil {
			t.Errorf("decoding update body: %v", err)
		}
		*updates = append(*updates, update.Listener)
		fmt.Fprintf(w, `{"listener": {"id": %q}}`, testListenerID)
	})
	mux.HandleFunc("GET /lbaas/loadbalancers/"+testLBID, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"loadbalancer": {"id": %q, "provisioning_status": "ACTIVE"}}`, testLBID)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	return &OpenStack{
		Octavia: &gophercloud.ServiceClient{
			ProviderClient: &gophercloud.ProviderClient{HTTPClient: *server.Client()},
			Endpoint:       server.URL + "/",
		},
	}
}

func TestEnsureListenerUpdatesTimeouts(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	tests := []struct {
		name                 string
		listenerMemberData   int
		timeoutMemberData    *int
		timeoutMemberConnect *int
		wantUpdate           map[string]any
	}{
		{
			name:              "only member data timeout set",
			timeoutMemberData: intPtr(10000),
			wantUpdate:        map[string]any{"timeout_member_data": float64(10000)},
		},
		{
			name:                 "only member connect timeout set",
			timeoutMemberConnect: intPtr(3000),
			wantUpdate:           map[string]any{"timeout_member_connect": float64(3000)},
		},
		{
			// Before the fix this dereferenced the nil member connect timeout.
			name:               "member data timeout unchanged, member connect timeout unset",
			listenerMemberData: 10000,
			timeoutMemberData:  intPtr(10000),
		},
		{
			name: "no timeout set",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var updates []map[string]any
			os := newFakeOctavia(t, tt.listenerMemberData, &updates)

			_, err := os.EnsureListener(context.Background(), "listener", testLBID, nil, nil,
				nil, tt.timeoutMemberData, nil, tt.timeoutMemberConnect)
			require.NoError(t, err)

			if tt.wantUpdate == nil {
				assert.Empty(t, updates)
				return
			}
			require.Len(t, updates, 1)
			assert.Equal(t, tt.wantUpdate, updates[0])
		})
	}
}
