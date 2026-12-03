#!/usr/bin/env bash

# Runs .github/workflows/org-reconcile.yml locally: peribolos, then safe-settings.
# Both stages preview unless APPLY=true. Credentials use the workflow's names;
# SAFE_SETTINGS_* fall back to the ORG_RECONCILE_* App. All stages run in containers.
# Stages: peribolos_config builds the peribolos config from org-reconcile/teams.
#
# This is a temporary script to run the org-recncile locally until we
# have CI again.

log() { echo ">>> $@"; }
die() { echo "$@" >&2; exit 1; }
installed() { command -v "$1" &> /dev/null; }

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd) || exit 1
org=${GH_ORG:-openmcp}
host=${GHE_HOST:-github.tools.sap}
protocol=${GHE_PROTOCOL:-https}
api_base=$protocol://$host/api/v3
admin_repo=${ADMIN_REPO:-.github}
config_path=${CONFIG_PATH:-org-reconcile}
apply=${APPLY:-false}
peribolos_image=us-docker.pkg.dev/k8s-infra-prow/images/peribolos:v20260821-a61940897
# ghcr.io/github-community-projects/safe-settings:3.0.0, whose code matches the ref
# the repository-settings exporter pins.
safe_settings_image=ghcr.io/github-community-projects/safe-settings@sha256:02b59095dfa0d6155b3b02bae488222fd75ea8a8c1bf5a2e3d23dd825c9fa535
# Rendering the team files needs a Go toolchain; golang:1.27-alpine.
go_image=docker.io/library/golang@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280

# GHES 3.20 does not serve the API version safe-settings requests.
api_version=2022-11-28

case "$apply" in
    (true|false) ;;
    (*) die "APPLY must be true or false" ;;
esac

for tool in curl docker jq openssl; do
    installed "$tool" || die "$tool is required"
done

work=$(mktemp -d) || die "Cannot create a workspace"
chmod 700 "$work" || die "Cannot protect the workspace"
finish() {
    rm -rf -- "$work"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

b64url() {
    openssl base64 -A | tr '+/' '-_' | tr -d '='
}

# $1 = app id, $2 = PEM path; prints a short-lived App JWT.
app_jwt() {
    local header payload signature now
    now=$(date +%s) || die "Cannot read the clock"
    header=$(printf '%s' '{"alg":"RS256","typ":"JWT"}' | b64url) || die "Cannot encode the JWT header"
    payload=$(printf '{"iat":%d,"exp":%d,"iss":%s}' "$((now - 60))" "$((now + 540))" "$1" | b64url) ||
        die "Cannot encode the JWT claims"
    signature=$(printf '%s' "$header.$payload" | openssl dgst -sha256 -sign "$2" | b64url) ||
        die "Cannot sign the JWT"
    printf '%s.%s.%s' "$header" "$payload" "$signature"
}

# $1 = HTTP status, $2 = response file, $3 = response headers.
authentication_failed() {
    echo "GitHub App authentication failed with HTTP $1: $(jq -r '.message // "no message"' "$2" 2>/dev/null)" >&2
    echo "  local time: $(date -u '+%Y-%m-%dT%H:%M:%SZ')" >&2
    echo "  server time: $(awk '/^[Dd][Aa][Tt][Ee]:/ {sub(/\r$/,""); sub(/^[^:]*:[[:space:]]*/,""); print; exit}' "$3")" >&2
    echo "  The App id and private key must belong to the same App on $host." >&2
    exit 1
}

# $1 = JWT; prints the installation id for $org.
installation_id() {
    local status id
    status=$(curl -sS -o "$work/installations.json" -w '%{http_code}' -D "$work/installations.headers" \
        -H "Authorization: Bearer $1" \
        -H 'Accept: application/vnd.github+json' \
        -H "X-GitHub-Api-Version: $api_version" \
        "$api_base/app/installations?per_page=100") || die "Cannot reach $api_base"
    [[ $status == 2* ]] || authentication_failed "$status" "$work/installations.json" "$work/installations.headers"
    jq -e --arg org "$org" \
        '[.[] | select((.account.login | ascii_downcase) == ($org | ascii_downcase))] | length == 1' \
        "$work/installations.json" >/dev/null || die "Expected exactly one $org installation on $host"
    id=$(jq -r --arg org "$org" \
        '.[] | select((.account.login | ascii_downcase) == ($org | ascii_downcase)) | .id' \
        "$work/installations.json")
    [[ $id =~ ^[1-9][0-9]*$ ]] || die "Invalid installation id for $org"
    printf '%s' "$id"
}

# $1 = JWT, $2 = installation id; prints a token file path.
installation_token() {
    local status
    status=$(curl -sS -o "$work/token.json" -w '%{http_code}' -D "$work/token.headers" -X POST \
        -H "Authorization: Bearer $1" \
        -H 'Accept: application/vnd.github+json' \
        -H "X-GitHub-Api-Version: $api_version" \
        "$api_base/app/installations/$2/access_tokens") || die "Cannot request an installation token"
    [[ $status == 2* ]] || authentication_failed "$status" "$work/token.json" "$work/token.headers"
    jq -e '.token | type == "string" and length > 0' "$work/token.json" >/dev/null ||
        die "Installation token response carried no token"
    printf '%s' "$(jq -r '.token' "$work/token.json")" >"$work/token" || die "Cannot store the installation token"
    chmod 600 "$work/token" || die "Cannot protect the installation token"
    printf '%s' "$work/token"
}

# $1 = env prefix; prints the path to a usable PEM, writing the env value when needed.
private_key_file() {
    local path_var contents target
    path_var=$1_PRIVATE_KEY_PATH
    if [[ -n ${!path_var:-} ]]; then
        [[ -f ${!path_var} ]] || die "${!path_var} is not a file"
        target=${!path_var}
    else
        contents=${1}_PRIVATE_KEY
        contents=${!contents:-}
        [[ -n "$contents" ]] || die "Set $1_PRIVATE_KEY or $1_PRIVATE_KEY_PATH"
        target=$work/$1.pem
        # Keys routed through CI or shells often arrive with escaped newlines.
        printf '%s\n' "${contents//\\n/$'\n'}" >"$target" || die "Cannot write the private key"
        chmod 600 "$target" || die "Cannot protect the private key"
    fi
    openssl pkey -in "$target" -noout >/dev/null 2>&1 || die "$target is not a usable private key"
    printf '%s' "$target"
}

declare -a pipeline=()

# Checks the App credentials and defaults safe-settings to the peribolos App.
_require_credentials() {
    [[ ${ORG_RECONCILE_APP_ID:-} =~ ^[1-9][0-9]*$ ]] || die "ORG_RECONCILE_APP_ID must be the numeric GitHub App id"
    [[ -n ${ORG_RECONCILE_PRIVATE_KEY:-${ORG_RECONCILE_PRIVATE_KEY_PATH:-}} ]] ||
        die "Set ORG_RECONCILE_PRIVATE_KEY or ORG_RECONCILE_PRIVATE_KEY_PATH"
    SAFE_SETTINGS_APP_ID=${SAFE_SETTINGS_APP_ID:-$ORG_RECONCILE_APP_ID}
    if [[ -z ${SAFE_SETTINGS_PRIVATE_KEY:-${SAFE_SETTINGS_PRIVATE_KEY_PATH:-}} ]]; then
        SAFE_SETTINGS_PRIVATE_KEY=${ORG_RECONCILE_PRIVATE_KEY:-}
        SAFE_SETTINGS_PRIVATE_KEY_PATH=${ORG_RECONCILE_PRIVATE_KEY_PATH:-}
        SAFE_SETTINGS_REUSES_ORG_RECONCILE=true
    else
        SAFE_SETTINGS_REUSES_ORG_RECONCILE=false
    fi
}

_peribolos_config() {
    [[ -d "$root/$config_path/teams" ]] || die "Missing $config_path/teams"
    mkdir -p "$work/cache" || die "Cannot create the build cache"
    # The image runs as an unprivileged uid, so cache and module downloads need a writable path.
    docker run --rm --user "$(id -u):$(id -g)" \
        -v "$root:/src:ro" \
        -v "$work:/out" \
        -v "$work/cache:/cache" \
        -e GOCACHE=/cache/go \
        -e GOPATH=/cache/gopath \
        -e HOME=/cache/home \
        -e GITHUB_TOKEN \
        -w /src/hack/peribolos-config \
        "$go_image" go run . \
        --teams "/src/$config_path/teams" --org "$org" --output /out/peribolos.yaml
}
pipeline+=( peribolos_config )

_peribolos() {
    local key jwt installation token status
    [[ -f "$work/peribolos.yaml" ]] || die "No generated config; run the peribolos_config stage first"
    key=$(private_key_file ORG_RECONCILE) || return
    jwt=$(app_jwt "$ORG_RECONCILE_APP_ID" "$key") || return
    installation=$(installation_id "$jwt") || return
    token=$(installation_token "$jwt" "$installation") || return

    local args=(
        --config-path /config/peribolos.yaml
        --github-endpoint "$api_base"
        --fix-collaborators
        --fix-org
        --fix-org-members
        --fix-teams
        --fix-team-members
        --fix-team-repos=false # team repos are managed by safe-settings
        --min-admins=3
        --maximum-removal-delta=1
        --require-self=false
        --ignore-invitees
        --ignore-enterprise-teams # org membership comes from the declared teams alone
    )

    if [[ "$apply" == "true" ]]; then
        # actually apply changes.
        args+=( --confirm=true )
    fi

    # The token is written inside the container so its file mode stays out of the image's hands.
    GITHUB_TOKEN=$(<"$token") docker run --rm \
        -v "$root:/workspace:ro" \
        -v "$work/peribolos.yaml:/config/peribolos.yaml:ro" \
        -w /workspace \
        -e GITHUB_TOKEN \
        --entrypoint sh \
        "$peribolos_image" \
        -c 'umask 077; printf %s "$GITHUB_TOKEN" > /tmp/token; exec /ko-app/peribolos --github-token-path /tmp/token "$@"' sh \
        "${args[@]}"
}
pipeline+=( peribolos )

_safe_settings() {
    local key nop
    [[ $SAFE_SETTINGS_REUSES_ORG_RECONCILE == true ]] && log "reusing the peribolos App credentials"
    key=$(private_key_file SAFE_SETTINGS) || return
    [[ $apply == true ]] && nop=false || nop=true

    # -e without a value forwards the variable, keeping the key out of the process arguments.
    APP_ID="$SAFE_SETTINGS_APP_ID" PRIVATE_KEY="$(<"$key")" \
    GH_ORG="$org" GHE_HOST="$host" GHE_PROTOCOL="$protocol" \
    ADMIN_REPO="$admin_repo" CONFIG_PATH="$config_path" FULL_SYNC_NOP="$nop" \
    GHES_API_VERSION="$api_version" NODE_OPTIONS="--require /patch/ghes-api-version.cjs" \
    docker run --rm \
        -v "$root/hack/ghes-api-version.cjs:/patch/ghes-api-version.cjs:ro" \
        -e APP_ID -e PRIVATE_KEY -e GH_ORG -e GHE_HOST -e GHE_PROTOCOL \
        -e ADMIN_REPO -e CONFIG_PATH -e FULL_SYNC_NOP \
        -e GHES_API_VERSION -e NODE_OPTIONS \
        "$safe_settings_image" node ./full-sync.js
}
pipeline+=( safe_settings )

_run_pipeline() {
    local stages=("$@") stage
    [[ ${#stages[@]} -gt 0 ]] || stages=("${pipeline[@]}")
    for stage in "${stages[@]}"; do
        case " ${pipeline[*]} " in
            (*" $stage "*) ;;
            (*) die "Unknown stage: $stage" ;;
        esac
        log "stage $stage"
        # The workflow chains the jobs, so a failed stage must stop the run.
        _$stage || die "stage $stage failed"
    done
}

subcmd=${1:-run}
[[ $# -gt 0 ]] && shift

case "$subcmd" in
    (list) printf '%s\n' "${pipeline[@]}";;
    (run) _require_credentials; _run_pipeline "$@";;
    (*) die "Usage: $0 [list|run [stage...]]";;
esac
