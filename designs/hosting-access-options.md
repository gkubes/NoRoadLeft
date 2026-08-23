# Hosting and Private Access Options

## Context

NoRoadLeft needs shared server-side storage so multiple users, initially the project owner and Adrienne, can access the same exploration history. The application may run on a Raspberry Pi, but it must not require inbound router ports or reveal the home IP address.

## Option 1: Tailscale Serve

Install Tailscale on the Raspberry Pi and each authorized phone. Bind NoRoadLeft to localhost and publish it privately with Tailscale Serve. The Pi establishes outbound connections, and tailnet access-control rules restrict access to named users.

**Advantages:** genuinely private, simple setup, no port forwarding, and free for this personal two-user deployment. The Personal plan currently supports up to six users, unlimited user devices, and 50 tagged resources.

**Tradeoffs:** every client needs Tailscale, and Serve uses a `*.ts.net` hostname. Using the Route 53 domain would require additional private DNS and certificate configuration.

Reference: [Tailscale pricing](https://tailscale.com/pricing), [Tailscale Serve](https://tailscale.com/docs/features/tailscale-serve)

## Option 2: Cloudflare Tunnel and Access

Run `cloudflared` on the Pi to maintain an outbound-only tunnel. Publish a Route 53-owned hostname through Cloudflare and place Cloudflare Access authentication in front of the application. Permit only approved identities.

**Advantages:** no client VPN, polished custom hostname, no inbound ports, and the home IP remains hidden.

**Tradeoffs:** the hostname is publicly resolvable and protected at Cloudflare's edge rather than being network-private. The simplest configuration uses Cloudflare authoritative DNS; retaining Route 53 DNS may require Cloudflare's partial/CNAME setup and an eligible plan.

Reference: [Cloudflare Tunnel](https://developers.cloudflare.com/tunnel/), [self-hosted Access applications](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/)

## Option 3: AWS Verified Access

Use AWS Verified Access with IAM Identity Center or an OIDC provider. Connect the home network to an AWS VPC before exposing the Pi through a Verified Access endpoint.

**Advantages:** integrates with Route 53, AWS identity, certificates, policies, and audit tooling.

**Tradeoffs:** Verified Access targets VPC-reachable resources rather than creating a lightweight outbound Pi tunnel. It requires substantially more networking and identity infrastructure. At the currently published starting rate of $0.27 per HTTP application-hour, one continuously active endpoint is approximately $197 per 30-day month, excluding data transfer and supporting services.

Reference: [Verified Access](https://docs.aws.amazon.com/verified-access/latest/ug/what-is-verified-access.html), [pricing](https://aws.amazon.com/verified-access/pricing/)

## Option 4: AWS VPN

AWS Client VPN plus Site-to-Site VPN can connect user devices through a VPC to the home network.

**Advantages:** fully private connectivity and integration with AWS networking.

**Tradeoffs:** requires VPC routing and customer-gateway configuration and incurs endpoint, connection, public IPv4, and transfer charges. It is unnecessarily complex for two personal users.

Reference: [AWS VPN](https://docs.aws.amazon.com/vpn/), [AWS VPN pricing](https://aws.amazon.com/vpn/pricing/)

## Current Recommendation

Start with Tailscale Serve. It is the smallest, least expensive genuinely private solution for two trusted users. Reconsider Cloudflare Tunnel and Access if installation of a client VPN becomes unacceptable or a custom Route 53 hostname becomes a priority. AWS options are not recommended at the current scale.

Pricing and plan limits are time-sensitive and must be verified before implementation.
