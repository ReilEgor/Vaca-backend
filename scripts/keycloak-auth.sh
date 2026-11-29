#!/bin/sh
# Sets up registration and sign-in of the realm: the Vaca theme, the terms of use, a sign-up form with
# only the e-mail and the password, and, when deployments/smtp.env is filled in, e-mails through Gmail
# with confirmation of the address. Safe to run again. It changes a running Keycloak, nothing is recreated.
#
#   sh scripts/keycloak-auth.sh
#
# COMPOSE_FILES, KC_ADMIN and KC_ADMIN_PASSWORD point it at another stack than the demo one.
set -eu
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../deployments"

PY=$(command -v python3 || command -v python)
FILES=${COMPOSE_FILES:--f docker-compose.smoke.yml}
# shellcheck disable=SC2086 # the list of files is several words
compose() { docker compose $FILES "$@"; }
kc() { compose exec -T keycloak /opt/keycloak/bin/kcadm.sh "$@"; }

kc config credentials --server http://localhost:8080 --realm master \
	--user "${KC_ADMIN:-admin}" --password "${KC_ADMIN_PASSWORD:-smoke-admin}" >/dev/null 2>&1 ||
	{ echo "error: cannot sign in to Keycloak" >&2; exit 1; }

# The theme is copied in, so that changes reach a running container. A mounted theme is read only and
# up to date already.
container=$(compose ps -q keycloak)
docker cp keycloak-themes/vaca/. "$container:/opt/keycloak/themes/vaca" >/dev/null 2>&1 ||
	compose exec -T keycloak test -f /opt/keycloak/themes/vaca/login/theme.properties

kc update realms/vaca_realm -s loginTheme=vaca -s displayName=Vaca -s 'displayNameHtml=Vaca.'
echo "theme: vaca"

# The terms must be accepted to sign up.
terms=$(kc get authentication/flows/registration/executions -r vaca_realm |
	"$PY" -c 'import json,sys
for e in json.load(sys.stdin):
    if e.get("providerId") == "registration-terms-and-conditions":
        e["requirement"] = "REQUIRED"
        print(json.dumps(e))')
printf '%s' "$terms" | kc update authentication/flows/registration/executions -r vaca_realm -f -
echo "terms of use: required at sign-up"

# Names are not asked at sign-up; administrators still set them for managers.
kc get users/profile -r vaca_realm |
	"$PY" -c 'import json,sys
p = json.load(sys.stdin)
for a in p["attributes"]:
    if a["name"] in ("firstName", "lastName"):
        a.pop("required", None)
        a["permissions"] = {"view": ["admin"], "edit": ["admin"]}
print(json.dumps(p))' |
	kc update users/profile -r vaca_realm -f -
echo "sign-up form: e-mail and password"

if [ ! -f smtp.env ]; then
	echo "e-mail: skipped, deployments/smtp.env is missing"
	exit 0
fi
# The password goes to Keycloak through standard input, never through a command line.
smtp=$("$PY" -c 'import json
v = {}
for line in open("smtp.env", encoding="utf-8-sig"):
    key, sep, value = line.strip().partition("=")
    if sep and not key.startswith("#"):
        v[key] = value.strip().strip("\"")
user, password = v.get("SMTP_USER", ""), v.get("SMTP_PASSWORD", "").replace(" ", "")
if user and password:
    print(json.dumps({"verifyEmail": True, "smtpServer": {
        "host": "smtp.gmail.com", "port": "587", "starttls": "true", "ssl": "false", "auth": "true",
        "user": user, "password": password, "from": user, "fromDisplayName": "Vaca"}}))')
if [ -z "$smtp" ]; then
	echo "e-mail: skipped, SMTP_USER or SMTP_PASSWORD is empty in deployments/smtp.env"
	exit 0
fi
printf '%s' "$smtp" | kc update realms/vaca_realm -f -
echo "e-mail: Gmail SMTP on, addresses are confirmed at sign-up"
