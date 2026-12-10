#!/bin/sh
set -eu

load_secret() {
	name=$1
	file_var=${1}_FILE
	value=$(printenv "$name" || true)
	file=$(printenv "$file_var" || true)
	if [ -n "$value" ] && [ -n "$file" ]; then
		echo "meerkat-council: set $name or $file_var, not both" >&2
		exit 2
	fi
	if [ -z "$value" ] && [ -z "$file" ] && [ -f "$2" ]; then
		file=$2
	fi
	if [ -n "$file" ]; then
		value=$(cat "$file")
	fi
	unset "$file_var"
	if [ -n "$value" ]; then
		export "$name=$value"
	fi
}

config_root=/config
auth_dir=${MEERKAT_AUTH_DIR:-/var/lib/meerkat-auth}

case "${1:-}" in
daemon)
	load_secret GH_TOKEN /run/secrets/meerkat_gh_token
	load_secret MEERKAT_AUTH_TOKEN /run/secrets/meerkat_auth_token
	if [ -z "${GH_TOKEN:-}" ]; then
		echo "meerkat-council daemon: set GH_TOKEN, GH_TOKEN_FILE or the secret /run/secrets/meerkat_gh_token" >&2
		exit 2
	fi
	mkdir -p "$auth_dir/omp" "$auth_dir/agy"
	MEERKAT_OMP_CRED_DIR=$auth_dir/omp /opt/meerkat-council/scripts/prepare-omp-dir.sh council "$config_root"
	export MEERKAT_AUTH_DIR="$auth_dir"
	;;
app)
	load_secret COUNCIL_WEBHOOK_SECRET /run/secrets/meerkat_council_webhook_secret
	if [ -n "${COUNCIL_WEBHOOK_SECRET:-}" ]; then
		secret_file=$(yq -e '.app.webhookSecretFile' "$config_root/council/runtime.yaml")
		if [ ! -f "$secret_file" ] || [ "$(cat "$secret_file")" != "$COUNCIL_WEBHOOK_SECRET" ]; then
			mkdir -p "$(dirname "$secret_file")"
			(umask 077 && printf '%s\n' "$COUNCIL_WEBHOOK_SECRET" >"$secret_file")
		fi
		unset COUNCIL_WEBHOOK_SECRET
	fi
	;;
*)
	echo "usage: meerkat-entrypoint app|daemon [meerkat-council flags]" >&2
	exit 2
	;;
esac

exec meerkat-council "$@" --config-root "$config_root"
