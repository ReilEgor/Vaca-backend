#!/bin/sh
# Creates the certificate of docker-compose.https.yml in deployments/certs/.
#   sh scripts/https-cert.sh [host name]
# With mkcert installed (and "mkcert -install" run once) browsers trust it. Otherwise it is self-signed
# and the browser warns. A public server needs a certificate of a real authority instead.
set -eu

host=${1:-localhost}
dir=$(dirname "$0")/../deployments/certs
mkdir -p "$dir"
cd "$dir"

if command -v mkcert >/dev/null 2>&1; then
	mkcert -cert-file server.crt -key-file server.key "$host" localhost 127.0.0.1
else
	# Git Bash would otherwise rewrite the subject as a Windows path.
	MSYS_NO_PATHCONV=1 openssl req -x509 -newkey rsa:2048 -nodes -days 825 \
		-keyout server.key -out server.crt -subj "/CN=$host" \
		-addext "subjectAltName=DNS:$host,DNS:localhost,IP:127.0.0.1"
	echo "Self-signed: the browser will warn. Open https://$host and https://$host:8443 once and accept."
fi
echo "Certificate written to deployments/certs/"
