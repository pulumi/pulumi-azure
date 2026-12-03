# golangci-lint type-checks every dependency of provider/ from source, and since
# terraform-provider-azurerm v5.12 split its services into one package per
# resource, that holds ~17 GB live. Without a limit the Go heap peaks near 40 GB
# and the runner (16 GB) kills the lint job. A soft memory limit makes the GC
# collect before the heap doubles, and fewer packages in flight keeps the peak
# close to the live set.
lint: export GOMEMLIMIT := 12GiB
lint: export GOMAXPROCS := 2
