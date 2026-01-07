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
	"fmt"
	"log"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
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

	logger.Info("Reconciling CommonNetworkPolicy", "name", req.Name, "namespace", req.Namespace)

	// Fetch the CommonNetworkPolicy instance
	cnp := &netopv1.CommonNetworkPolicy{}
	if err := r.Get(ctx, req.NamespacedName, cnp); err != nil {
		logger.Error(err, "unable to fetch CommonNetworkPolicy")
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	nsSelectorMap, err := metav1.LabelSelectorAsMap(cnp.Spec.NamespaceSelector)
	if err != nil {
		logger.Error(err, "unable to convert label selector to map")
		return ctrl.Result{}, err
	}
	nsSelector := labels.SelectorFromSet(nsSelectorMap)

	logger.Info("Fetched CommonNetworkPolicy", "name", cnp.Name,
		"nsSelector", nsSelector.String(),
		"prefix", cnp.Spec.NamePrefix)

	applicableNamespaces := &corev1.NamespaceList{}
	if err := r.List(ctx, applicableNamespaces); err != nil {
		logger.Error(err, "unable to list all namespaces")
		return ctrl.Result{}, err
	}

	logger.Info("Fetched namespaces", "count", len(applicableNamespaces.Items))

	for _, ns := range applicableNamespaces.Items {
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

		if !nsSelector.Matches(labels.Set(ns.Labels)) {
			logger.Info("Skipping namespace", "ns", ns.Name, "reason", "does not match selector")

			// remove managed netpol if exists, as ns is no longer applicable
			existing := &networkingv1.NetworkPolicy{}
			err = r.Get(context.TODO(), types.NamespacedName{Name: networkPolicy.Name, Namespace: networkPolicy.Namespace}, existing)
			if err == nil {
				logger.Info("Removing NetworkPolicy", "name", networkPolicy.Name, "namespace", networkPolicy.Namespace)
				err = r.Delete(context.TODO(), existing)
				if err != nil {
					logger.Error(err, "Error deleting NetworkPolicy", "name", networkPolicy.Name, "namespace", networkPolicy.Namespace)
					return ctrl.Result{}, err
				}
			}
			continue
		}
		logger.Info("Including namespace", "ns", ns.Name)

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
		fmt.Println("Error setting controller reference:", err)
		return err
	}

	found := &networkingv1.NetworkPolicy{}
	err = r.Get(context.TODO(), types.NamespacedName{Name: networkPolicy.Name, Namespace: networkPolicy.Namespace}, found)
	if err != nil && errors.IsNotFound(err) {
		log.Printf("Creating Network Policy %s/%s\n", networkPolicy.Namespace, networkPolicy.Name)
		err = r.Create(context.TODO(), networkPolicy)
		if err != nil {
			fmt.Println("Error creating network policy", err)
			return err
		}
	} else if err != nil {
		fmt.Println("Error creating network policy", err)
		return err
	} else if !reflect.DeepEqual(networkPolicy.Spec, found.Spec) {
		log.Printf("Network Policy %s/%s out of sync, updating it\n", networkPolicy.Namespace, networkPolicy.Name)
		found.Spec = networkPolicy.Spec
		err = r.Update(context.TODO(), found)
		if err != nil {
			fmt.Println("Error updating network policy", err)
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
