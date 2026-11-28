#!/bin/sh
# End-to-end check of the course-work services on Docker Compose with a real Keycloak.
#   sh scripts/smoke.sh          build, run the scenario, remove the stack
#   KEEP=1 sh scripts/smoke.sh   leave the stack running afterwards
set -eu

cd "$(dirname "$0")/../deployments"
export MSYS_NO_PATHCONV=1

API=http://localhost:18880/api/v1
KC=http://localhost:18881
RABBIT=http://localhost:18882
PY=$(command -v python3 || command -v python)

compose() { docker compose -f docker-compose.smoke.yml "$@"; }
cleanup() {
	code=$?
	if [ "$code" -ne 0 ]; then
		echo "--- service logs ---" >&2
		compose logs --tail 30 user-service notification-service payment-service dataprocessor-service >&2 || true
	fi
	[ -n "${KEEP:-}" ] || compose down -v --remove-orphans >/dev/null 2>&1 || true
	exit "$code"
}
trap cleanup EXIT INT TERM

step() { printf '\n==> %s\n' "$*"; }

# wait_for DESCRIPTION COMMAND...: retries for up to four minutes.
wait_for() {
	desc=$1
	shift
	i=0
	until "$@" >/dev/null 2>&1; do
		i=$((i + 1))
		[ "$i" -lt 120 ] || {
			echo "error: timed out waiting for $desc" >&2
			exit 1
		}
		sleep 2
	done
	echo "$desc: ready"
}

# json EXPR: reads JSON from stdin and prints the Python expression over "d".
json() { "$PY" -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

# expect DESCRIPTION STATUS METHOD URL TOKEN [BODY]: leaves the response body in $BODY.
expect() {
	desc=$1 want=$2 method=$3 url=$4 token=$5 data=${6:-}
	out=$(curl -sS --max-time 20 -w '\n%{http_code}' -X "$method" "$url" \
		${token:+-H "Authorization: Bearer $token"} -H 'Content-Type: application/json' ${data:+-d "$data"})
	got=$(printf '%s' "$out" | tail -n 1)
	BODY=$(printf '%s' "$out" | sed '$d')
	[ "$got" = "$want" ] || {
		echo "error: $desc: got $got, want $want; body: $BODY" >&2
		exit 1
	}
	echo "$desc -> $got"
}

kcadm() { compose exec -T keycloak /opt/keycloak/bin/kcadm.sh "$@"; }

step "build and start"
compose down -v --remove-orphans >/dev/null 2>&1 || true
compose up -d --build --quiet-pull

wait_for "keycloak realm" curl -sf "$KC/realms/vaca_realm"
for path in users/me notifications billing/plans analytics/demand; do
	wait_for "api /$path" sh -c "code=\$(curl -s -o /dev/null -w '%{http_code}' $API/$path); [ \$code = 200 ] || [ \$code = 401 ]"
done

step "create test users in Keycloak"
kcadm config credentials --server http://localhost:8080 --realm master --user admin --password smoke-admin >/dev/null
# A password grant is only for this test; the real frontend client uses the code flow with PKCE.
kcadm create clients -r vaca_realm -s clientId=smoke -s publicClient=true -s directAccessGrantsEnabled=true >/dev/null
PASSWORD="Smoke-$("$PY" -c 'import secrets; print(secrets.token_hex(8))')-A1"
for role in user manager admin; do
	kcadm create users -r vaca_realm -s "username=$role@smoke.test" -s "email=$role@smoke.test" -s enabled=true \
		-s emailVerified=true -s firstName="$role" -s lastName=Smoke >/dev/null
	kcadm set-password -r vaca_realm --username "$role@smoke.test" --new-password "$PASSWORD" >/dev/null
	kcadm add-roles -r vaca_realm --uusername "$role@smoke.test" --rolename "$role" >/dev/null
done
token() {
	curl -sS "$KC/realms/vaca_realm/protocol/openid-connect/token" -d grant_type=password -d client_id=smoke \
		-d "username=$1@smoke.test" -d "password=$PASSWORD" | json 'd["access_token"]'
}
USER_TOKEN=$(token user)
MANAGER_TOKEN=$(token manager)
ADMIN_TOKEN=$(token admin)

step "profile, roles and subscriptions"
expect "no token" 401 GET "$API/users/me" ""
expect "profile" 200 GET "$API/users/me" "$USER_TOKEN"
USER_ID=$(printf '%s' "$BODY" | json 'd["id"]')
expect "user in admin area" 403 GET "$API/admin/users" "$USER_TOKEN"
expect "manager lists users" 200 GET "$API/admin/users" "$MANAGER_TOKEN"
expect "filter-trigger" 201 POST "$API/users/me/subscriptions" "$USER_TOKEN" '{"keyword":"golang"}'
expect "telegram code" 201 POST "$API/users/me/telegram/code" "$USER_TOKEN"
CODE=$(printf '%s' "$BODY" | json 'd["code"]')

step "link the chat through the bot webhook"
curl -sSf -X POST "http://localhost:18880/telegram/webhook" -H 'X-Telegram-Bot-Api-Secret-Token: smoke-webhook' \
	-H 'Content-Type: application/json' \
	-d "{\"message\":{\"text\":\"/start $CODE\",\"chat\":{\"id\":4242,\"type\":\"private\"}}}" >/dev/null
expect "profile after linking" 200 GET "$API/users/me" "$USER_TOKEN"
[ "$(printf '%s' "$BODY" | json 'd["telegram_linked"]')" = True ] || {
	echo "error: the chat is not linked" >&2
	exit 1
}

step "a scraped vacancy flows to the catalog and to a notification"
RESULT='{"TaskID":"00000000-0000-0000-0000-000000000001","Vacancies":[{"title":"Senior Golang Developer","company":"Acme","location":"Київ","salary":"$4000-5000","link":"https://jobs.dou.ua/vacancies/1/"}]}'
PAYLOAD=$(RESULT="$RESULT" "$PY" -c 'import json,os; print(json.dumps({"properties":{},"routing_key":"vacancy_result_queue","payload":os.environ["RESULT"],"payload_encoding":"string"}))')
published() {
	curl -sS -u guest:guest -H 'Content-Type: application/json' -d "$PAYLOAD" \
		"$RABBIT/api/exchanges/%2F/amq.default/publish" | grep -q '"routed":true'
}
wait_for "the processor queue" published
in_catalog() { curl -sS -H "Authorization: Bearer $USER_TOKEN" "$API/catalog/vacancies?query=golang" | grep -q '"total":1'; }
wait_for "the vacancy in the catalog" in_catalog
delivered() { curl -sS -H "Authorization: Bearer $USER_TOKEN" "$API/notifications" | grep -q '"status":"sent"'; }
wait_for "the notification" delivered
# The statistics are recalculated on a schedule; the administrator does not wait for it.
expect "user cannot recalculate" 403 POST "$API/analytics/refresh" "$USER_TOKEN"
expect "recalculate" 204 POST "$API/analytics/refresh" "$ADMIN_TOKEN"
expect "analytics" 200 GET "$API/analytics/demand?skill=go" ""
printf '%s' "$BODY" | grep -q '"vacancies":1' || {
	echo "error: analytics does not count the vacancy: $BODY" >&2
	exit 1
}

expect "dashboard cards" 200 GET "$API/analytics/insights" ""

step "subscribe, upgrade the limit, refund"
expect "plans" 200 GET "$API/billing/plans" ""
expect "no card yet" 402 POST "$API/billing/subscription" "$USER_TOKEN" '{"plan":"pro"}'
expect "card" 201 POST "$API/billing/payment-methods" "$USER_TOKEN" \
	'{"token":"tok_smoke","brand":"visa","last4":"4242","exp_month":12,"exp_year":2099}'
expect "subscribe" 200 POST "$API/billing/subscription" "$USER_TOKEN" '{"plan":"pro"}'
pro() { curl -sS -H "Authorization: Bearer $USER_TOKEN" "$API/users/me" | grep -q '"plan":"pro"'; }
wait_for "the pro plan in the profile" pro
expect "history" 200 GET "$API/billing/transactions" "$USER_TOKEN"
TX=$(printf '%s' "$BODY" | json 'd["items"][0]["id"]')
expect "receipt" 200 GET "$API/billing/transactions/$TX/receipt" "$USER_TOKEN"
expect "user cannot refund" 403 POST "$API/billing/manage/transactions/$TX/refund" "$USER_TOKEN"
expect "refund" 200 POST "$API/billing/manage/transactions/$TX/refund" "$MANAGER_TOKEN"
expect "stats" 200 GET "$API/billing/admin/stats" "$ADMIN_TOKEN"

step "blocking"
expect "manager blocks" 204 POST "$API/admin/users/$USER_ID/block" "$MANAGER_TOKEN"
expect "blocked user" 403 GET "$API/users/me" "$USER_TOKEN"
expect "admin unblocks" 204 POST "$API/admin/users/$USER_ID/unblock" "$ADMIN_TOKEN"
expect "unblocked user" 200 GET "$API/users/me" "$USER_TOKEN"

step "administration"
expect "manager cannot create managers" 403 POST "$API/admin/managers" "$MANAGER_TOKEN" '{}'
expect "new manager" 201 POST "$API/admin/managers" "$ADMIN_TOKEN" \
	"{\"email\":\"second@smoke.test\",\"first_name\":\"Second\",\"last_name\":\"Manager\",\"password\":\"$PASSWORD\"}"
NEW_ID=$(printf '%s' "$BODY" | json 'd["id"]')
expect "delete the manager" 204 DELETE "$API/admin/users/$NEW_ID" "$ADMIN_TOKEN"
expect "sources" 200 GET "$API/catalog/sources" "$MANAGER_TOKEN"
expect "channel settings" 200 GET "$API/notifications/admin/channels" "$ADMIN_TOKEN"
expect "gateway settings" 200 GET "$API/billing/admin/gateway" "$ADMIN_TOKEN"
expect "service states" 200 GET "$API/notifications/admin/services" "$ADMIN_TOKEN"

step "internal routes are not public"
expect "recipients through nginx" 404 GET "http://localhost:18880/internal/recipients" ""

step "smoke passed"
