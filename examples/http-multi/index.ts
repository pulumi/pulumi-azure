import * as azure from "@pulumi/azure";

const resourceGroup = new azure.core.ResourceGroup("examplehttpmulti");

// Define 3 HTTP Functions which only differ by number and the hello message
const http = [1, 2, 3].map(i =>
    new azure.appservice.HttpFunction(`F${i}`, {
        callback: async (context, request) => ({ status: 200, body: `Hi from F${i}` }),
    }),
);

// Define a timer function which will trigger every minute to keep other Function from being disposed on idle
const warmer = new azure.appservice.TimerFunction("Warmer", {
    schedule: { second: 0 },
    callback: async (context, timer) => {
        // Do nothing, it's just a warmer
    },
});

// Create a Linux Function App containing multiple functions. Without `os`, the helpers create the
// deprecated FunctionApp, as in v6; the other examples cover that path.
const app = new azure.appservice.MultiCallbackFunctionApp("http-multi", {
    os: "linux",
    resourceGroupName: resourceGroup.name,
    nodeVersion: "~22",
    functions: [ ...http, warmer],
});

export const urls = http.map(f => app.endpoint.apply(ep => `${ep}${f.name}`));
