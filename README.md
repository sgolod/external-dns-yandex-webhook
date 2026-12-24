# ExternalDNS - Yandex Cloud DNS Webhook

This is an [ExternalDNS provider](https://github.com/kubernetes-sigs/external-dns/blob/master/docs/tutorials/webhook-provider.md) for [Yandex Cloud DNS](https://cloud.yandex.com/en/services/dns).
It runs alongside ExternalDNS and uses a Yandex Cloud service account key to manage DNS records.

## Installation

This webhook provider is run easiest as sidecar within the `external-dns` pod. This can be achieved using the official
`external-dns` Helm chart and [its support for the `webhook` provider type](https://kubernetes-sigs.github.io/external-dns/latest/charts/external-dns/#providers).

Setting the `provider.name` to `webhook` allows configuration of the
`external-dns-yandex-webhook` via a few additional values:

```yaml
policy: sync
provider:
  name: webhook
  webhook:
    image:
      repository: ghcr.io/sgolod/external-dns-yandex-webhook
      tag: "1.1.0"  # Use after the v1.1.0 release
    args:
      - --folder-id=YOUR_FOLDER_ID
      - --auth-key-file=/etc/kubernetes/key.json
    extraVolumeMounts:
      - name: yandexconfig
        mountPath: /etc/kubernetes/
        readOnly: true
    resources: {}
    securityContext:
      runAsUser: 1000
```

The referenced `extraVolumeMount` points to a `Secret` containing the service account key file for Yandex Cloud authentication.

## Upgrading from 1.0.1 to 1.1.0

Once the image is published, change only `provider.webhook.image.tag` to `"1.1.0"`.
Keep the existing Secret, CLI flags, ownership settings and `policy: sync`.
The webhook uses the ExternalDNS v0.24.0 Go library and retains webhook protocol v1.

- The webhook reads all pages of each DNS zone. A failed page aborts the listing.
  Review the first sync with ExternalDNS in dry-run mode if a zone spans multiple pages.
  Previously unseen owned records may now be candidates for deletion.
- Creates and updates use the TTL supplied by ExternalDNS, including TTL-only updates.
  The fallback is 300 seconds when no positive TTL is supplied.
- Each write waits for the Yandex Cloud operation to complete. Submission and polling
  share a 10-second deadline per record set. A timeout does not cancel the cloud operation.
  Writes run sequentially, so allow enough time for the full batch in the ExternalDNS webhook client.
- The readiness flag for `/healthz` is synchronized with webhook startup.

## Command Line Arguments

The webhook accepts these command line arguments:

- `--folder-id`: Yandex Cloud folder ID where your DNS zones are located.
- `--auth-key-file`: Path to the Yandex Cloud service account key file (default `/etc/kubernetes/key.json`).
- `--webhook-port`: Webhook HTTP port (default `8888`).
- `--health-port`: Health check port (default `8080`).

## Authentication

For authentication, this webhook uses a service account key file. To create one:

1. Create a service account in Yandex Cloud with the necessary permissions for DNS management
2. Create a service account key using the Yandex Cloud CLI:

```shell
# Install Yandex Cloud CLI if you haven't already
# https://cloud.yandex.com/en/docs/cli/quickstart

# Create the IAM key JSON file
yc iam key create iamkey \
  --service-account-id=<your service account ID> \
  --format=json \
  --output=key.json
```

3. Add this file to your Kubernetes Secret

Create a Secret with the service account key file:

```shell
kubectl create secret generic yandexconfig --namespace external-dns --from-file=key.json
```

and then add it as an extraVolume to within the `values.yaml` of external-dns:

```yaml
extraVolumes:
  - name: yandexconfig
    secret:
      secretName: yandexconfig
```

## Development

Use Go 1.27.3 or later and a C compiler for the race detector.

```sh
go mod tidy -diff
go build ./...
go vet ./...
go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

## Releases

Pushes, pull requests and manual runs of [GitHub Actions](https://github.com/sgolod/external-dns-yandex-webhook/actions/workflows/go.yml) run lint, build, vet, race tests, vulnerability scanning and GoReleaser configuration checks.
Pushing a version tag such as `v1.0.1` also publishes a GitHub release and a multi-platform image for Linux AMD64 and ARM64.
Use the image tag without the leading `v`.
