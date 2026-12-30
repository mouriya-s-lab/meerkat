#!/bin/sh
set -eu

usage() {
	echo "usage: $0 <council|qa> <config-root>" >&2
	exit 2
}

[ "$#" -eq 2 ] || usage
case "$1" in
council | qa) component=$1 ;;
*) usage ;;
esac

root=$2
cred_dir=${MEERKAT_OMP_CRED_DIR:-$HOME/.omp/agent}
runtime="$root/$component/runtime.yaml"
source_config="$root/$component/omp/config.yml"

command -v yq >/dev/null || { echo "prepare-omp-dir: yq (mikefarah/yq v4) is required" >&2; exit 1; }
[ -f "$runtime" ] || { echo "prepare-omp-dir: $runtime not found" >&2; exit 1; }
[ -f "$source_config" ] || { echo "prepare-omp-dir: $source_config not found" >&2; exit 1; }

profile=$(yq -e '.omp.profile' "$runtime")
case "$profile" in
	default | [!A-Za-z0-9]* | *[!A-Za-z0-9._-]*) echo "prepare-omp-dir: omp.profile must be a named omp profile, got '$profile'" >&2; exit 1 ;;
esac
agent_dir=$HOME/.omp/profiles/$profile/agent

mkdir -p "$agent_dir"
cp "$source_config" "$agent_dir/config.yml"
for name in agent.db agent.db-wal agent.db-shm; do
	ln -sfn "$cred_dir/$name" "$agent_dir/$name"
done
if [ -f "$cred_dir/models.yml" ]; then
	ln -sfn "$cred_dir/models.yml" "$agent_dir/models.yml"
fi
echo "prepared $component $agent_dir"
