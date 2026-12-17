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
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// stateFromJSON builds a resource state from JSON, which keeps the property names readable.
func stateFromJSON(t *testing.T, s string) resource.PropertyMap {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &m))
	return resource.NewPropertyMapFromMap(m)
}

func TestServicePlanFromPlan(t *testing.T) {
	t.Parallel()
	plan := stateFromJSON(t, `{
		"id": "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/serverFarms/p",
		"name": "p", "resourceGroupName": "rg", "location": "eastus",
		"kind": "linux", "reserved": true, "perSiteScaling": false, "zoneRedundant": false,
		"sku": {"tier": "Basic", "size": "B1", "capacity": 2},
		"__meta": "{\"schema_version\":\"1\"}",
		"__pulumi_raw_state_delta": {"obj": {}}
	}`)

	got, err := servicePlanFromPlan.transform(context.Background(), plan)
	require.NoError(t, err)
	assert.Equal(t, stateFromJSON(t, `{
		"id": "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/serverFarms/p",
		"name": "p", "resourceGroupName": "rg", "location": "eastus",
		"kind": "linux", "reserved": true, "perSiteScalingEnabled": false, "zoneBalancingEnabled": false,
		"skuName": "B1", "workerCount": 2, "osType": "Linux",
		"__meta": "{\"schema_version\":\"1\"}"
	}`), got)

	// A ServicePlan's own state is left alone.
	again, err := servicePlanFromPlan.transform(context.Background(), got)
	require.NoError(t, err)
	assert.Equal(t, got, again)
}

func TestServicePlanFromPlanOSType(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]string{
		`{"sku": {"tier": "Dynamic", "size": "Y1"}}`:                    "Windows",
		`{"sku": {"tier": "Dynamic", "size": "Y1"}, "reserved": true}`:  osLinux,
		`{"sku": {"tier": "Premium", "size": "P1v3"}, "isXenon": true}`: "WindowsContainer",
	} {
		got, err := servicePlanFromPlan.transform(context.Background(), stateFromJSON(t, state))
		require.NoError(t, err)
		assert.Equal(t, resource.NewStringProperty(want), got[propOSType], state)
	}
}

func TestWebAppFromAppService(t *testing.T) {
	t.Parallel()
	appService := stateFromJSON(t, `{
		"id": "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/a",
		"name": "a", "appServicePlanId": "plan", "defaultSiteHostname": "a.azurewebsites.net",
		"appSettings": {"KEY": "value"}, "siteConfig": {"linuxFxVersion": ""}, "__meta": "{}"
	}`)

	got, err := webAppFromAppService(false).transform(context.Background(), appService)
	require.NoError(t, err)
	assert.Equal(t, stateFromJSON(t, `{
		"id": "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/a",
		"name": "a", "servicePlanId": "plan", "defaultHostname": "a.azurewebsites.net",
		"appSettings": {"KEY": "value"}, "__meta": "{\"schema_version\":\"1\"}"
	}`), got)
}

func TestFunctionAppFromFunctionApp(t *testing.T) {
	t.Parallel()
	functionApp := stateFromJSON(t, `{
		"name": "f", "appServicePlanId": "plan", "version": "~4", "storageAccountName": "sa", "osType": ""
	}`)

	got, err := functionAppFromFunctionApp(false).transform(context.Background(), functionApp)
	require.NoError(t, err)
	assert.Equal(t, stateFromJSON(t, `{
		"name": "f", "servicePlanId": "plan", "functionsExtensionVersion": "~4", "storageAccountName": "sa",
		"__meta": "{\"schema_version\":\"1\"}"
	}`), got)
}

// An app cannot move between Windows and Linux: when the new type is for the other operating
// system, the translated state has no name, so the new resource gets a new one and replaces the old.
func TestLegacyAppServiceStateOSMismatch(t *testing.T) {
	t.Parallel()
	const (
		windowsAppService  = `{"name": "a", "appServicePlanId": "p", "siteConfig": {"linuxFxVersion": ""}}`
		linuxAppService    = `{"name": "a", "appServicePlanId": "p", "siteConfig": {"linuxFxVersion": "NODE|20"}}`
		windowsFunctionApp = `{"name": "f", "appServicePlanId": "p", "osType": ""}`
		linuxFunctionApp   = `{"name": "f", "appServicePlanId": "p", "osType": "linux"}`
	)
	for name, tc := range map[string]struct {
		state     string
		transform legacyAppServiceState
		keepsName bool
	}{
		"Windows AppService to WindowsWebApp":       {windowsAppService, webAppFromAppService(false), true},
		"Windows AppService to LinuxWebApp":         {windowsAppService, webAppFromAppService(true), false},
		"Linux AppService to LinuxWebApp":           {linuxAppService, webAppFromAppService(true), true},
		"Linux AppService to WindowsWebApp":         {linuxAppService, webAppFromAppService(false), false},
		"Windows FunctionApp to WindowsFunctionApp": {windowsFunctionApp, functionAppFromFunctionApp(false), true},
		"Windows FunctionApp to LinuxFunctionApp":   {windowsFunctionApp, functionAppFromFunctionApp(true), false},
		"Linux FunctionApp to LinuxFunctionApp":     {linuxFunctionApp, functionAppFromFunctionApp(true), true},
		"Linux FunctionApp to WindowsFunctionApp":   {linuxFunctionApp, functionAppFromFunctionApp(false), false},
	} {
		got, err := tc.transform.transform(context.Background(), stateFromJSON(t, tc.state))
		require.NoError(t, err)
		assert.Equal(t, tc.keepsName, got.HasValue(azureName), name)
		assert.True(t, got.HasValue(propServicePlanID), name)
	}
}
