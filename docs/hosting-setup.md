# First cloud server and domain

A straightforward match for this repository is one Docker-capable Linux server.
You do not need separate frontend, worker and database hosting accounts.

## 1. Create the server

Create a [DigitalOcean account](https://cloud.digitalocean.com/registrations/new),
then create a Droplet using its [Docker Marketplace image](https://marketplace.digitalocean.com/apps/docker).
Choose Basic / Regular, 2 vCPUs and 4 GiB memory, and a region near your expected
users. The [listed price](https://www.digitalocean.com/pricing/droplets) is $24/month
before taxes and optional services, checked November 30, 2026. Confirm the checkout
price. This is one practical option, not a requirement to use this provider.

Add your public SSH key when creating the server. If you do not already have one,
you can generate a dedicated key on your computer:

```sh
ssh-keygen -t ed25519 -f ~/.ssh/riskengine_deploy
cat ~/.ssh/riskengine_deploy.pub
```

Paste the `.pub` output into the provider's SSH-key field. Record the new server's
public IPv4 address. Use the provider firewall to allow website ports 80/443 and
SSH port 22 for administration; leave 5432 and 8080 closed externally.

## 2. Choose a website address

Register a domain using [Cloudflare Registrar](https://www.cloudflare.com/domains/)
or another registrar. Domain registration is a separate yearly cost; the exact
price depends on the available name and extension. You can use a subdomain such
as `demo.yourdomain.com` and keep the root domain for a portfolio later.

In your registrar's DNS settings, add:

| Field | Value |
|---|---|
| Type | A |
| Name | demo |
| IPv4 address / content | Your server's public IP |
| TTL | Auto/default |
| Cloudflare proxy status, if applicable | DNS only (gray cloud) |

For this configuration, keep Cloudflare proxying off: Caddy handles HTTPS directly,
and public request limits rely on seeing the visitor's address. Do not add an
AAAA record unless the corresponding IPv6 address is configured on the server.
[Cloudflare's DNS guide](https://developers.cloudflare.com/dns/manage-dns-records/how-to/create-dns-records/)
shows where to add the record.

Wait until this returns your server's address:

```sh
dig +short demo.yourdomain.com
```

## 3. Connect and launch

From your computer (substitute the actual public IP):

```sh
ssh -i ~/.ssh/riskengine_deploy root@YOUR_SERVER_IP
```

On the server, verify Docker and install Git/OpenSSL if needed:

```sh
docker --version
docker compose version
apt-get update
apt-get install -y git openssl
```

The Docker image should include Docker and Compose. If it does not, follow the
[official Ubuntu installation instructions](https://docs.docker.com/engine/install/ubuntu/)
before continuing.

Then:

```sh
git clone https://github.com/thomxsnguyen/dependecy-graph-auditor.git
cd dependecy-graph-auditor
./deploy/setup.sh demo.yourdomain.com
./deploy/manage.sh up
```

If the repository is private, configure GitHub access on the server first. The
hostname above must be replaced with your actual hostname; `YOUR_SERVER_IP` and
`yourdomain.com` are placeholders.

Visit `https://demo.yourdomain.com`. Visitors can submit `express` / `4.18.2` without
an account. Confirm `/ready` returns HTTP 200. Caddy will provision the certificate
when the hostname resolves correctly and ports 80/443 are reachable.

For updates, backups and troubleshooting, follow [deployment](deployment.md).
Server ownership still includes maintaining Docker/OS updates and off-server
backups; the scripts make the application startup repeatable, not maintenance-free.
