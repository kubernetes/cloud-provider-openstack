/*
Copyright 2027 The Kubernetes Authors.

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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/cloud-provider-openstack/pkg/autohealing/healthcheck"
)

func TestRepairWorkerResizeError(t *testing.T) {
	const serverID = "0b7e1a52-2f2c-4a4e-9a43-1e6a1c7d9f10"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/actions/resize"):
			w.WriteHeader(http.StatusBadRequest)
		case strings.HasSuffix(r.URL.Path, "/action"):
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPatch:
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"uuid":"c"}`))
		case strings.HasSuffix(r.URL.Path, "/os-volume_attachments"):
			_, _ = w.Write([]byte(`{"volumeAttachments":[]}`))
		case strings.HasPrefix(r.URL.Path, "/servers/"):
			_, _ = w.Write([]byte(`{"server":{"status":"SHUTOFF"}}`))
		case strings.HasSuffix(r.URL.Path, "/nodegroups"):
			_, _ = w.Write([]byte(`{"nodegroups":[]}`))
		default:
			_, _ = w.Write([]byte(`{"status":"UPDATE_COMPLETE","node_count":2}`))
		}
	}))
	defer srv.Close()

	client := &gophercloud.ServiceClient{ProviderClient: &gophercloud.ProviderClient{}, Endpoint: srv.URL + "/"}
	node := healthcheck.NodeInfo{
		IsWorker: true,
		KubeNode: apiv1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "worker-0"},
			Status:     apiv1.NodeStatus{NodeInfo: apiv1.NodeSystemInfo{MachineID: serverID}},
		},
	}
	kubeClient := fake.NewClientset(node.KubeNode.DeepCopy())
	provider := CloudProvider{KubeClient: kubeClient, Nova: client, Magnum: client, Cinder: client}

	// Already rebooted long ago, so Repair goes straight to replacing the node.
	node.RebootAt = time.Now().Add(-time.Hour)
	unHealthyNodes[serverID] = node
	defer delete(unHealthyNodes, serverID)

	err := provider.Repair(context.Background(), []healthcheck.NodeInfo{node})
	if err == nil {
		t.Error("expected an error when the cluster resize fails")
	}
	if _, ok := unHealthyNodes[serverID]; !ok {
		t.Error("node was forgotten although the cluster resize failed")
	}
	if _, err := kubeClient.CoreV1().Nodes().Get(context.Background(), "worker-0", metav1.GetOptions{}); err != nil {
		t.Errorf("node was removed although the cluster resize failed: %v", err)
	}
}
