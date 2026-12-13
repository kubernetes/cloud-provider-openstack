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

package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
	apiv1 "k8s.io/api/core/v1"
	nwv1 "k8s.io/api/networking/v1"
	apimetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	nwlisters "k8s.io/client-go/listers/networking/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
)

func tlsIngress(namespace, name, class string, secrets ...string) *nwv1.Ingress {
	ing := &nwv1.Ingress{ObjectMeta: apimetav1.ObjectMeta{
		Namespace:   namespace,
		Name:        name,
		Annotations: map[string]string{IngressKey: class},
	}}
	for _, secret := range secrets {
		ing.Spec.TLS = append(ing.Spec.TLS, nwv1.IngressTLS{SecretName: secret})
	}
	return ing
}

func TestSecretEventHandler(t *testing.T) {
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, ing := range []*nwv1.Ingress{
		tlsIngress("default", "web", IngressClass, "other", "cert", "cert"),
		tlsIngress("default", "no-tls", IngressClass),
		tlsIngress("default", "other-secret", IngressClass, "other"),
		tlsIngress("default", "other-class", "nginx", "cert"),
		tlsIngress("kube-system", "other-namespace", IngressClass, "cert"),
	} {
		assert.NoError(t, indexer.Add(ing))
	}
	c := &Controller{
		ingressLister: nwlisters.NewIngressLister(indexer),
		queue:         workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[any]()),
	}
	defer c.queue.ShutDown()

	secret := func(version string) *apiv1.Secret {
		return &apiv1.Secret{ObjectMeta: apimetav1.ObjectMeta{Namespace: "default", Name: "cert", ResourceVersion: version}}
	}
	expected := Event{Obj: cache.ObjectName{Namespace: "default", Name: "web"}, Type: CertificateEvent}
	handler := c.secretEventHandler()

	// Neither the start of the controller nor a resync is a change.
	handler.OnAdd(secret("1"), true)
	handler.OnUpdate(secret("1"), secret("1"))
	assert.Equal(t, 0, c.queue.Len())

	// Several changes before the ingress is handled are handled once.
	handler.OnAdd(secret("1"), false)
	handler.OnUpdate(secret("1"), secret("2"))
	if assert.Equal(t, 1, c.queue.Len()) {
		event, _ := c.queue.Get()
		assert.Equal(t, expected, event)
	}
}

func TestStripSecret(t *testing.T) {
	stripped, err := stripSecret(&apiv1.Secret{
		ObjectMeta: apimetav1.ObjectMeta{
			Namespace:       "default",
			Name:            "cert",
			ResourceVersion: "1",
			Annotations:     map[string]string{"kubectl.kubernetes.io/last-applied-configuration": "sensitive"},
		},
		Data: map[string][]byte{IngressSecretKeyName: []byte("sensitive")},
	})
	assert.NoError(t, err)
	assert.Equal(t, &apiv1.Secret{
		ObjectMeta: apimetav1.ObjectMeta{Namespace: "default", Name: "cert", ResourceVersion: "1"},
	}, stripped)
}

func TestBarbicanSecretName(t *testing.T) {
	secret := func(cert, key string) *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: apimetav1.ObjectMeta{Name: "cert"},
			Data:       map[string][]byte{IngressSecretCertName: []byte(cert), IngressSecretKeyName: []byte(key)},
		}
	}
	name := barbicanSecretName("kube_ingress_c_default_web_", secret("cert", "key"))

	assert.Regexp(t, "^kube_ingress_c_default_web_cert_[0-9a-f]{16}$", name)
	assert.Equal(t, name, barbicanSecretName("kube_ingress_c_default_web_", secret("cert", "key")))
	assert.NotEqual(t, name, barbicanSecretName("kube_ingress_c_default_web_", secret("new", "key")))
	assert.NotEqual(t, name, barbicanSecretName("kube_ingress_c_default_web_", secret("cert", "new")))
	assert.NotEqual(t, name, barbicanSecretName("kube_ingress_c_default_web_", secret("certk", "ey")))
}
