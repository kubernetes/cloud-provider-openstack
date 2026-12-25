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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"

	cpoutil "k8s.io/cloud-provider-openstack/pkg/util"
)

// A Service sharing a load balancer it does not own keeps the health monitor name EnsureLoadBalancer gave it when UpdateLoadBalancer runs on a node change.
func TestUpdateLoadBalancerKeepsTheSharedServicesMonitorName(t *testing.T) {
	const (
		cluster    = "cluster"
		lbID       = "lb-shared"
		listenerID = "listener-1"
		poolID     = "pool-1"
		monitorID  = "monitor-1"
	)
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: "db", Annotations: map[string]string{
			ServiceAnnotationLoadBalancerID:                  lbID,
			ServiceAnnotationLoadBalancerEnableHealthMonitor: "true",
		}},
		Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 20001, NodePort: 30001, Protocol: corev1.ProtocolTCP}}},
	}
	lbaas := &LbaasV2{LoadBalancer{
		opts: LoadBalancerOpts{
			SubnetID:              "subnet-1",
			LBMethod:              "ROUND_ROBIN",
			MonitorDelay:          cpoutil.MyDuration{Duration: 5 * time.Second},
			MonitorTimeout:        cpoutil.MyDuration{Duration: 3 * time.Second},
			MonitorMaxRetries:     2,
			MonitorMaxRetriesDown: 2,
		},
		eventRecorder: record.NewFakeRecorder(16),
	}}
	ensured := cpoutil.Sprintf255(monitorFormat, 0, lbaas.GetLoadBalancerName(context.Background(), cluster, service))

	var renamed []string
	reply := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	monitor := map[string]any{"id": monitorID, "name": ensured, "type": "TCP", "delay": 5, "timeout": 3, "max_retries": 2, "max_retries_down": 2, "pools": []any{map[string]any{"id": poolID}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2.0/lbaas/loadbalancers/{id}", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"loadbalancer": map[string]any{"id": lbID, "name": "kube_service_cluster_kube-system_keeper", "provisioning_status": "ACTIVE"}})
	})
	mux.HandleFunc("GET /v2.0/lbaas/listeners", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"listeners": []any{map[string]any{"id": listenerID, "protocol": "TCP", "protocol_port": 20001}}})
	})
	mux.HandleFunc("GET /v2.0/lbaas/pools", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"pools": []any{map[string]any{"id": poolID, "protocol": "TCP", "lb_algorithm": "ROUND_ROBIN", "healthmonitor_id": monitorID, "listeners": []any{map[string]any{"id": listenerID}}}}})
	})
	mux.HandleFunc("GET /v2.0/lbaas/pools/{id}/members", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"members": []any{}})
	})
	mux.HandleFunc("GET /v2.0/lbaas/healthmonitors/{id}", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"healthmonitor": monitor})
	})
	mux.HandleFunc("PUT /v2.0/lbaas/healthmonitors/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			HealthMonitor struct {
				Name string `json:"name"`
			} `json:"healthmonitor"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		renamed = append(renamed, body.HealthMonitor.Name)
		reply(w, map[string]any{"healthmonitor": monitor})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	lbaas.lb = &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{HTTPClient: *server.Client()},
		Endpoint:       server.URL + "/",
		ResourceBase:   server.URL + "/v2.0/",
	}

	if err := lbaas.UpdateLoadBalancer(context.Background(), cluster, service, nil); err != nil {
		t.Fatalf("UpdateLoadBalancer: %v", err)
	}
	if len(renamed) > 0 {
		t.Errorf("UpdateLoadBalancer renamed the monitor EnsureLoadBalancer named %q to %v, so every node change writes it again", ensured, renamed)
	}
}
