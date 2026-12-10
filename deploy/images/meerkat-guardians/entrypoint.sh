#!/bin/sh
set -eu

load_secret() {
	name=$1
	file_var=${1}_FILE
	value=$(printenv "$name" || true)
	file=$(printenv "$file_var" || true)
	if [ -n "$value" ] && [ -n "$file" ]; then
		echo "meerkat-guardians: set $name or $file_var, not both" >&2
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

load_secret GH_TOKEN /run/secrets/meerkat_gh_token
load_secret MEERKAT_AUTH_TOKEN /run/secrets/meerkat_auth_token
if [ -z "${GH_TOKEN:-}" ]; then
	echo "meerkat-guardians: set GH_TOKEN, GH_TOKEN_FILE or the secret /run/secrets/meerkat_gh_token" >&2
	exit 2
fi

auth_dir=${MEERKAT_AUTH_DIR:-/var/lib/meerkat-auth}
mkdir -p "$auth_dir/omp" "$auth_dir/agy"
MEERKAT_OMP_CRED_DIR=$auth_dir/omp /opt/meerkat-guardians/scripts/prepare-omp-dir.sh guardians /config
export MEERKAT_AUTH_DIR="$auth_dir"

exec meerkat-guardians --config-root /config "$@"
