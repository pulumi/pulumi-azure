// Copyright 2016-2026, Pulumi Corporation.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package provider

import (
	"context"
	"slices"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// Patches 0010-0012 keep azure.appservice.Plan, AppService and FunctionApp, which upstream removed
// in v5.0. The resources that supersede them alias their tokens, so a program can change a
// resource's type to its replacement, keeping its name, and the engine treats it as the same
// resource. The engine then hands the new resource the old one's state, whose shape differs: run
// through the new resource's state upgraders, it fails, and without `osType` a ServicePlan would be
// replaced. These transforms translate that state: they keep the properties both resources share,
// rename the ones that only changed name, and leave the rest (`siteConfig`, `authSettings`, `logs`,
// `backup`) for the next read to fill in. Once the resource is read or updated, its state has the
// new shape and the transform does nothing.
type legacyAppServiceState struct {
	// marker is a property only the old resource's state has.
	marker resource.PropertyKey
	// current is a property the new resource always has in its state.
	current resource.PropertyKey
	// shared properties have the same name and shape in both resources.
	shared []resource.PropertyKey
	// renamed maps an old property to the new resource's property with the same meaning.
	renamed map[resource.PropertyKey]resource.PropertyKey
	// derive sets the properties computed from several old ones.
	derive func(old, translated resource.PropertyMap)
	// wasLinux, when set, reports whether the old resource ran on Linux; linux says whether the new
	// resource does. An app cannot move between Windows and Linux, so when they differ the
	// translated state leaves out the name: the new resource then gets a new name and replaces the
	// old one, as it would without the alias.
	wasLinux func(old resource.PropertyMap) bool
	linux    bool
}

// Property names used in more than one translation.
const (
	propResourceGroupName resource.PropertyKey = "resourceGroupName"
	propTags              resource.PropertyKey = "tags"
	propKind              resource.PropertyKey = "kind"
	propIdentity          resource.PropertyKey = "identity"
	propOSType            resource.PropertyKey = "osType"
	propSkuName           resource.PropertyKey = "skuName"
	propAppServicePlanID  resource.PropertyKey = "appServicePlanId"
	propServicePlanID     resource.PropertyKey = "servicePlanId"
	propMeta              resource.PropertyKey = "__meta"

	osLinux = "Linux"
)

func (l legacyAppServiceState) transform(_ context.Context, pm resource.PropertyMap) (resource.PropertyMap, error) {
	if _, ok := pm[l.marker]; !ok {
		return pm, nil
	}
	if _, ok := pm[l.current]; ok {
		return pm, nil
	}
	out := resource.PropertyMap{}
	for _, k := range append([]resource.PropertyKey{"id"}, l.shared...) {
		if v, ok := pm[k]; ok {
			out[k] = v
		}
	}
	for from, to := range l.renamed {
		if v, ok := pm[from]; ok {
			out[to] = v
		}
	}
	if l.derive != nil {
		l.derive(pm, out)
	}
	if l.wasLinux != nil && l.wasLinux(pm) != l.linux {
		delete(out, azureName)
	}
	// The new resources are all at schema version 1, and their upgraders expect their own earlier
	// shapes: mark the translated state as current so that none of them run. Leaving out the
	// timeouts restores the new resource's defaults.
	out[propMeta] = resource.NewStringProperty(`{"schema_version":"1"}`)
	return out, nil
}

// servicePlanFromPlan translates azure.appservice.Plan state for azure.appservice.ServicePlan.
var servicePlanFromPlan = legacyAppServiceState{
	marker:  fieldSku,
	current: propSkuName,
	shared: []resource.PropertyKey{
		azureName, propResourceGroupName, azureLocation, propTags, propKind, "reserved",
		"appServiceEnvironmentId", "maximumElasticWorkerCount",
	},
	renamed: map[resource.PropertyKey]resource.PropertyKey{
		"perSiteScaling": "perSiteScalingEnabled",
		"zoneRedundant":  "zoneBalancingEnabled",
	},
	derive: func(old, out resource.PropertyMap) {
		if sku := old[fieldSku]; sku.IsObject() {
			if size, ok := sku.ObjectValue()["size"]; ok {
				out[propSkuName] = size
			}
			if capacity, ok := sku.ObjectValue()["capacity"]; ok {
				out["workerCount"] = capacity
			}
		}
		// osType forces a new plan, so it has to match what Azure reports for the old one.
		osType := "Windows"
		if v := old["reserved"]; v.IsBool() && v.BoolValue() {
			osType = osLinux
		} else if v := old["isXenon"]; v.IsBool() && v.BoolValue() {
			osType = "WindowsContainer"
		}
		out[propOSType] = resource.NewStringProperty(osType)
	},
}

// appShared are the properties AppService and FunctionApp share with the apps that supersede them.
var appShared = []resource.PropertyKey{
	azureName, propResourceGroupName, azureLocation, propTags, "appSettings", "connectionStrings",
	"customDomainVerificationId", "enabled", "httpsOnly", propIdentity, "keyVaultReferenceIdentityId",
	"outboundIpAddresses", "possibleOutboundIpAddresses",
}

// webAppFromAppService translates azure.appservice.AppService state for
// azure.appservice.LinuxWebApp (linux) or WindowsWebApp.
func webAppFromAppService(linux bool) legacyAppServiceState {
	return legacyAppServiceState{
		marker:  propAppServicePlanID,
		current: propServicePlanID,
		shared: append(slices.Clone(appShared),
			"clientAffinityEnabled", "outboundIpAddressLists", "possibleOutboundIpAddressLists",
			"storageAccounts"),
		renamed: map[resource.PropertyKey]resource.PropertyKey{
			propAppServicePlanID:  propServicePlanID,
			"defaultSiteHostname": "defaultHostname",
			"clientCertEnabled":   "clientCertificateEnabled",
			"clientCertMode":      "clientCertificateMode",
		},
		// A Linux AppService sets siteConfig.linuxFxVersion.
		wasLinux: func(old resource.PropertyMap) bool {
			siteConfig := old["siteConfig"]
			if siteConfig.IsArray() && len(siteConfig.ArrayValue()) > 0 {
				siteConfig = siteConfig.ArrayValue()[0]
			}
			if !siteConfig.IsObject() {
				return false
			}
			v := siteConfig.ObjectValue()["linuxFxVersion"]
			return v.IsString() && v.StringValue() != ""
		},
		linux: linux,
	}
}

// functionAppFromFunctionApp translates azure.appservice.FunctionApp state for
// azure.appservice.LinuxFunctionApp (linux) or WindowsFunctionApp.
func functionAppFromFunctionApp(linux bool) legacyAppServiceState {
	return legacyAppServiceState{
		marker:  propAppServicePlanID,
		current: propServicePlanID,
		shared: append(slices.Clone(appShared),
			"dailyMemoryTimeQuota", "defaultHostname", propKind, "storageAccountAccessKey",
			"storageAccountName"),
		renamed: map[resource.PropertyKey]resource.PropertyKey{
			propAppServicePlanID: propServicePlanID,
			"version":            "functionsExtensionVersion",
			"clientCertMode":     "clientCertificateMode",
		},
		// A Linux FunctionApp has osType "linux"; a Windows one, "".
		wasLinux: func(old resource.PropertyMap) bool {
			v := old[propOSType]
			return v.IsString() && strings.EqualFold(v.StringValue(), osLinux)
		},
		linux: linux,
	}
}
