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

The dev values enable Google sign-in using the `noroadleft-google-oauth` Secret in the same namespace. Create it before synchronizing using a local env file with `GOOGLE_OAUTH_CLIENT_ID`.

```sh
kubectl -n noroadleft create secret generic noroadleft-google-oauth \
  --from-env-file=/path/to/google-oauth.env
```

Set `googleAuth.existingSecret` if your Secret uses a different name.

To enable Garmin Connect account linking, set `garmin.existingSecret: noroadleft-garmin` in the environment's NoRoadLeft values. The Secret must define `GARMIN_CLIENT_ID` and `GARMIN_CLIENT_SECRET`. For the public site, register `https://noroadleft.com/api/v1/garmin/callback` in Garmin's Developer Portal and set `garmin.redirectURI` to that same URL.

New installs create the `noroadleft-backend` and `noroadleft-frontend` Deployments and the `noroadleft-pg` CloudNativePG cluster. Its first PostgreSQL pod is `noroadleft-pg-1`.

Upgrading from the old cluster name initializes a fresh PostgreSQL database.

Render the desired state first, then apply it:

```sh
helmfile --file helmfile/helmfile.yaml.gotmpl --environment dev template
helmfile --file helmfile/helmfile.yaml.gotmpl --environment dev sync
```

The development hostname is `localhost` and uses HTTP. Update the host, TLS configuration, API and frontend image tags, and storage class in `values/dev/` before using a real domain or production cluster.

## Cloudflare Tunnel

For a remotely managed Cloudflare Tunnel, run the connector in the NoRoadLeft namespace. Create a tunnel in Cloudflare and enter its connector token at a local terminal prompt. The command below uses Bash and passes the token to Kubernetes over stdin.

```bash
read -rsp 'Cloudflare tunnel token: ' tunnel_token
printf '\n'
if [ -n "$tunnel_token" ]; then
  printf '%s' "$tunnel_token" |
    kubectl -n noroadleft create secret generic cloudflared-tunnel --from-file=token=/dev/stdin
fi
unset tunnel_token
kubectl apply --server-side -f helmfile/cloudflared/deployment.yaml
kubectl -n noroadleft rollout status deployment/cloudflared --timeout=120s
```

On a k3s host with no standalone `kubectl`, use `k3s kubectl` with your cluster kubeconfig. In Cloudflare, add a published application route to the tunnel. To serve the React frontend and API on the same hostname, use `http://noroadleft-noroadleft-web.noroadleft.svc.cluster.local:8080` on a cluster with the default DNS suffix. Verify the published hostname at `/` and `/openapi.json`. Add the published frontend origin to the Google OAuth web client. To require browser sign-in, configure Cloudflare Access for that hostname before publishing the route.
