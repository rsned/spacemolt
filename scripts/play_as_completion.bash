# Shell helper and tab completion for play_as.
#
# Source this from ~/.bashrc:
#   source ~/spacemolt/spacemolt/scripts/play_as_completion.bash
#
# It defines `pa`, which runs play_as from the repo root whatever the current
# directory, and completes its argument from the agent ids under data/agents
# plus the handles in data/agent-aliases.yaml:
#   pa tru<Tab>      pa --debug runner-<Tab>

_SPACEMOLT_ROOT="${SPACEMOLT_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

pa() {
	(cd "$_SPACEMOLT_ROOT" && go run ./cmd/tools/play_as "$@")
}

_play_as_names() {
	local d="$_SPACEMOLT_ROOT/data/agents" a="$_SPACEMOLT_ROOT/data/agent-aliases.yaml"
	[ -d "$d" ] && find "$d" -mindepth 1 -maxdepth 1 -type d -printf '%f\n'
	# Handles: top-level "key: value" lines, comments and the empty map skipped.
	[ -f "$a" ] && sed -nE 's/^([A-Za-z0-9_.-]+)[[:space:]]*:[[:space:]]*[^[:space:]].*$/\1/p' "$a"
}

_play_as_complete() {
	local cur="${COMP_WORDS[COMP_CWORD]}"
	case "$cur" in
	-*)
		mapfile -t COMPREPLY < <(compgen -W "--debug --debug-full-payload --quiet-events --config --registry-url --xp-tracking=false --transport --record-dir --aliases" -- "$cur")
		;;
	*)
		mapfile -t COMPREPLY < <(compgen -W "$(_play_as_names)" -- "$cur")
		;;
	esac
}

complete -F _play_as_complete pa play_as
