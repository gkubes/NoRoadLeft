# NoRoadLeft Helmfile deployment

The `dev` environment installs, in order:

1. Gateway API v1.5.1 standard-channel CRDs from the upstream release;
2. CloudNativePG and its PostgreSQL CRDs in `cnpg-system`;
3. Traefik v3.7.11, with its Kubernetes Gateway provider and an HTTP Gateway in `gateway-system`;
4. NoRoadLeft and its HTTPRoute in `noroadleft`.

The Helmfile installs Traefik and enables its Kubernetes Gateway provider. The Traefik chart creates the `traefik` GatewayClass and the `noroadleft-dev` Gateway with an HTTP listener on port 80. Gateway API CRDs are applied separately because the Traefik chart does not package the standard Gateway API CRDs.

Create the required Secret before synchronizing. Keep the database password outside this repository.

```sh
kubectl create namespace noroadleft
kubectl -n noroadleft create secret generic noroadleft-db-auth \
  --from-literal=username=noroadleft \
  --from-literal=password='use-a-long-random-password'
```

Render the desired state first, then apply it:

```sh
helmfile --file helmfile/helmfile.yaml.gotmpl --environment dev template
helmfile --file helmfile/helmfile.yaml.gotmpl --environment dev sync
```

The development hostname is `localhost` and uses HTTP. Update the host, TLS configuration, image tag, and storage class in `values/dev/` before using a real domain or production cluster.
