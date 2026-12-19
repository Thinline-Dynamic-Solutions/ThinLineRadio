#!/bin/bash
#
# Local ThinLine Radio test server on its own copy of the test database.
#
#   ./dev-server.sh               # build client + server, start on http://127.0.0.1:3100
#   ./dev-server.sh --reset       # copy the test database again first (fresh data)
#   ./dev-server.sh --skip-build  # start with the last build
#
# The copy has push, email, billing, config sync, downstreams and health alerts
# turned off so nothing leaves this Mac. If a local ThinLine 911 database exists
# (t2a_local), the copy is connected to the local ThinLine 911 on port 8090 with
# its own key, so the ThinLine 911 page can sync end to end.
#
# Settings (environment):
#   TLR_DEV_PORT            3100
#   TLR_DEV_DB              tlr_dev
#   TLR_DEV_SOURCE_DB       thinline_test
#   TLR_DEV_DIR             /tmp/tlr-dev
#   TLR_DEV_ADMIN_PASSWORD  devadmin
#   TLR_DEV_T911_DB         t2a_local   (empty to skip)
#   TLR_DEV_T911_URL        http://127.0.0.1:8090/api/tone-alert

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PORT="${TLR_DEV_PORT:-3100}"
DB="${TLR_DEV_DB:-tlr_dev}"
SRC_DB="${TLR_DEV_SOURCE_DB:-thinline_test}"
WORK="${TLR_DEV_DIR:-/tmp/tlr-dev}"
ADMIN_PASSWORD="${TLR_DEV_ADMIN_PASSWORD:-devadmin}"
T911_DB="${TLR_DEV_T911_DB-t2a_local}"
T911_URL="${TLR_DEV_T911_URL:-http://127.0.0.1:8090/api/tone-alert}"
PGHOST="${PGHOST:-localhost}"
export PGHOST

RESET=false
SKIP_BUILD=false
for arg in "$@"; do
    case "$arg" in
        --reset) RESET=true ;;
        --skip-build) SKIP_BUILD=true ;;
        -h|--help) sed -n '2,21p' "$0"; exit 0 ;;
        *) echo "Unknown option: $arg"; exit 1 ;;
    esac
done

if [ "$DB" = "$SRC_DB" ]; then
    echo "TLR_DEV_DB must differ from the source database."; exit 1
fi

db_exists() { [ "$(psql -d postgres -Atc "SELECT 1 FROM pg_database WHERE datname = '$1'")" = "1" ]; }
sql() { psql -d "$DB" -v ON_ERROR_STOP=1 -q -c "$1"; }

mkdir -p "$WORK/data"
FRESH=false
if $RESET || ! db_exists "$DB"; then
    echo "== Copying $SRC_DB to $DB"
    dropdb --if-exists "$DB"
    if ! createdb -T "$SRC_DB" "$DB"; then
        echo "Could not copy $SRC_DB. Stop anything connected to it (the regular local server) and try again."
        exit 1
    fi
    FRESH=true

    echo "== Turning off anything that reaches outside this Mac"
    sql "UPDATE options SET value = 'false' WHERE key IN (
           'configSyncEnabled','centralManagementEnabled','stripePaywallEnabled','emailServiceEnabled',
           'systemHealthAlertsEnabled','noAudioAlertsEnabled','transcriptionFailureAlertsEnabled',
           'toneDetectionAlertsEnabled','hydraTranscriptionEnabled','radioReferenceEnabled',
           'toneDownstreamEnabled','audioEncryptionEnabled','publicRegistrationEnabled')"
    sql "UPDATE options SET value = '\"\"' WHERE key IN (
           'relayServerAPIKey','relayAccountRefreshToken','stripeSecretKey','stripeWebhookSecret',
           'emailSmtpPassword','emailSendGridApiKey','emailMailgunApiKey','emailServiceApiKey',
           'centralManagementAPIKey','centralManagementURL','configSyncPath','hydraAPIKey')"
    sql "UPDATE options SET value = '\"http://127.0.0.1:$PORT\"' WHERE key = 'baseUrl'"
    sql "DELETE FROM options WHERE key = 't911Connection'"
    sql "UPDATE downstreams SET disabled = true"
    sql "UPDATE talkgroups SET \"toneDownstreamEnabled\" = false"
    sql "UPDATE \"serverAlertDestinations\" SET enabled = false"
    sql "UPDATE \"publicApiWebhooks\" SET enabled = false"
    sql "DELETE FROM \"deviceTokens\""

    if [ -n "$T911_DB" ] && db_exists "$T911_DB"; then
        echo "== Connecting to the local ThinLine 911 ($T911_URL)"
        KEY="tlr-dev-$(openssl rand -hex 16)"
        psql -d "$T911_DB" -v ON_ERROR_STOP=1 -q -c "DELETE FROM t911_tlr_servers WHERE name = 'TLR dev server ($DB)'"
        psql -d "$T911_DB" -v ON_ERROR_STOP=1 -q -c "INSERT INTO t911_tlr_servers (name, api_key, created_at) VALUES ('TLR dev server ($DB)', '$KEY', $(date +%s)000)"
        sql "INSERT INTO options (key, value) VALUES ('t911Connection', '{\"url\":\"$T911_URL\",\"apiKey\":\"$KEY\"}')"
    fi
fi

# Same database login as the regular local config, pointed at the copy.
INI="$WORK/thinline-radio.ini"
grep -v '^db_name' "$ROOT/server/thinline-radio.ini" > "$INI"
echo "db_name = $DB" >> "$INI"
chmod 600 "$INI"

if ! $SKIP_BUILD; then
    echo "== Building client"
    (cd "$ROOT/client" && [ -d node_modules ] || npm install)
    (cd "$ROOT/client" && npx ng build --configuration development --output-hashing all --output-path "$WORK/client" >/dev/null)
    # Without the offline cache, a reload always shows the latest build.
    cp "$WORK/client/browser/safety-worker.js" "$WORK/client/browser/ngsw-worker.js"
    echo "== Building server"
    (cd "$ROOT/server" && go build -o "$WORK/thinline-radio" .)
fi

cd "$WORK"
if $FRESH; then
    ./thinline-radio -config "$INI" -base_dir "$WORK/data" -admin_password "$ADMIN_PASSWORD" >/dev/null
fi

echo "== ThinLine Radio dev server: http://127.0.0.1:$PORT/admin  (password: $ADMIN_PASSWORD)"
# TLR_T911_URL keeps the dev server's ThinLine 911 traffic on the local copy.
exec env TLR_WEBAPP_DIR="$WORK/client/browser" TLR_T911_URL="$T911_URL" ./thinline-radio -config "$INI" -base_dir "$WORK/data" -listen "127.0.0.1:$PORT"
