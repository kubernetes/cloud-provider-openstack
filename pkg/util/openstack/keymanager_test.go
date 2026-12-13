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
	"net/http/httptest"
	"path"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
)

func TestDeleteSecrets(t *testing.T) {
	var deleted []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted = append(deleted, path.Base(r.URL.Path))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"total": 5, "secrets": [
			{"name": "kube_ingress_c_default_web_tls", "secret_ref": "http://public/v1/secrets/former"},
			{"name": "kube_ingress_c_default_web_tls_1", "secret_ref": "http://public/v1/secrets/current"},
			{"name": "kube_ingress_c_default_web-api_tls_1", "secret_ref": "http://public/v1/secrets/other-ingress"},
			{"name": "my_kube_ingress_c_default_web_tls", "secret_ref": "http://public/v1/secrets/other"}
		]}`)
	}))
	defer server.Close()

	client := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{}, Endpoint: server.URL + "/"}

	err := DeleteSecrets(context.TODO(), client, "kube_ingress_c_default_web_", "http://internal/v1/secrets/current")
	assert.NoError(t, err)
	assert.Equal(t, []string{"former"}, deleted)

	deleted = nil
	err = DeleteSecrets(context.TODO(), client, "kube_ingress_c_default_web_")
	assert.NoError(t, err)
	assert.Equal(t, []string{"former", "current"}, deleted)
}
