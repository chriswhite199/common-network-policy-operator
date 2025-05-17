/*
Copyright 2025.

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
	"context"
	"log"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	netopv1 "chriswhite199/k8snetop/api/v1"
)

// CommonNetworkPolicyReconciler reconciles a CommonNetworkPolicy object
type CommonNetworkPolicyReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=netop.chriswhite199,resources=commonnetworkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=netop.chriswhite199,resources=commonnetworkpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=netop.chriswhite199,resources=commonnetworkpolicies/finalizers,verbs=update
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the CommonNetworkPolicy object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.4/pkg/reconcile
func (r *CommonNetworkPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := logf.FromContext(context.TODO())

	// TODO(user): your logic here
	logger.Info("Reconciling CommonNetworkPolicy", "name", req.Name, "namespace", req.Namespace)

	// Fetch the CommonNetworkPolicy instance
	cnp := &netopv1.CommonNetworkPolicy{}
	if err := r.Get(ctx, req.NamespacedName, cnp); err != nil {
		logger.Error(err, "unable to fetch CommonNetworkPolicy")
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	logger.Info("Fetched CommonNetworkPolicy", "name", cnp.Name, "excNs", cnp.Spec.ExcludeNamespaces)

	// Compile list of all namespaces and remove those excluded by the spec
	allNamespaces := &corev1.NamespaceList{}
	if err := r.List(ctx, allNamespaces); err != nil {
		logger.Error(err, "unable to list all namespaces")
		return ctrl.Result{}, err
	}
	logger.Info("Fetched all namespaces", "count", len(allNamespaces.Items))
	excludedNamespaces := make(map[string]bool)
	for _, ns := range cnp.Spec.ExcludeNamespaces {
		excludedNamespaces[ns] = true
	}
	logger.Info("Excluded namespaces", "count", len(excludedNamespaces))
	for _, ns := range allNamespaces.Items {
		if excludedNamespaces[ns.Name] {
			logger.Info("Excluding namespace", "ns", ns.Name)
			continue
		}
		logger.Info("Including namespace", "ns", ns.Name)

		name := cnp.Name
		if cnp.Spec.NamePrefix != "" {
			name = cnp.Spec.NamePrefix + "-" + name
		}

		networkPolicy := &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns.Name,
			},
			Spec: cnp.Spec.PolicySpec,
		}

		err := r.applyNetworkPolicy(cnp, networkPolicy)
		if err != nil {
			logger.Info("applyNetworkPolicy error ", "name", name, "namespace", ns.Name, "err", err)
			return reconcile.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

func (r *CommonNetworkPolicyReconciler) applyNetworkPolicy(instance *netopv1.CommonNetworkPolicy, networkPolicy *networkingv1.NetworkPolicy) error {
	err := controllerutil.SetControllerReference(instance, networkPolicy, r.Scheme)
	if err != nil {
		return err
	}

	found := &networkingv1.NetworkPolicy{}
	err = r.Get(context.TODO(), types.NamespacedName{Name: networkPolicy.Name, Namespace: networkPolicy.Namespace}, found)
	if err != nil && errors.IsNotFound(err) {
		log.Printf("Creating Network Policy %s/%s\n", networkPolicy.Namespace, networkPolicy.Name)
		err = r.Create(context.TODO(), networkPolicy)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	// updating the status
	if instance.Status.AppliedNamespacesMap == nil {
		instance.Status.AppliedNamespacesMap = make(map[string]string)
	}
	if found.Name == "" {
		delete(instance.Status.AppliedNamespacesMap, networkPolicy.Namespace)
	} else {
		instance.Status.AppliedNamespacesMap[networkPolicy.Namespace] = found.Name
	}
	err = r.Status().Update(context.Background(), instance)
	if err != nil {
		return err
	}

	if !reflect.DeepEqual(networkPolicy.Spec, found.Spec) {
		log.Printf("Updating Network Policy %s/%s\n", networkPolicy.Namespace, networkPolicy.Name)
		found.Spec = networkPolicy.Spec
		err = r.Update(context.TODO(), found)
		if err != nil {
			return err
		}
	}
	return nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *CommonNetworkPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&netopv1.CommonNetworkPolicy{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Named("commonnetworkpolicy").
		Watches(
			&corev1.Namespace{},
			handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
				// List all CommonNetworkPolicy resources and enqueue a reconcile request for each
				var requests []reconcile.Request
				cnpList := &netopv1.CommonNetworkPolicyList{}
				if err := mgr.GetClient().List(ctx, cnpList); err != nil {
					return requests
				}
				for _, cnp := range cnpList.Items {
					requests = append(requests, reconcile.Request{
						NamespacedName: types.NamespacedName{
							Name:      cnp.Name,
							Namespace: cnp.Namespace,
						},
					})
				}
				return requests
			}),
		).
		Complete(r)
}
