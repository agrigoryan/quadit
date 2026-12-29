#!/usr/bin/env bash
# A hand check of agent runs with the REAL programs: Claude Code and Codex
# each get one small task from a server that runs its own agents. It SENDS
# REAL PROMPTS, which cost money on the person's plans, so it is run by hand,
# never by CI, and asks first:
#
#   scripts/agent-run-check.sh [--yes]
#
# Everything it makes is in one throwaway folder, ~/.quadit-agent-check.XXXXXX
# (in the home folder, which a project's folder may be in): the quadit it
# builds, the server's data, the settings, the project folder, and the logs. The server listens on 127.0.0.1 on a free port (never 4780).
# Every QUADIT_ variable of the shell is unset first, so nothing of the
# person's own Quadit is touched.
#
# Steps: build quadit; start the server; set up a workspace and its owner;
# turn the server's agents on and run them on this computer; make two
# agents (one Claude Code, one Codex) and a project, and give the project
# its folder; assign one task to each agent ("write the word OK into
# check-claude.txt", or check-codex.txt, "and say done"); wait for both
# runs to end; judge each task by itself: it passes only when its run is
# done, it wrote its own file (a regular one) and it has a reply; stop the
# server, which stops its programs; say where the logs are, and exit
# non-zero naming each task that did not pass. The folder is kept.
#
# The programs run from Quadit's clean setup. Claude Code works under the
# person's own sign-in, and keeps the session it makes under
# ~/.claude/projects (the folder named after the project folder); the check
# names it at the end and deletes nothing there. Codex works in a folder of
# the server's data, so it needs a sign-in there: the check shows the
# command, and waits until it is signed in. That sign-in stays in the
# check's folder with everything else.
#
# Settings: AGENT_CHECK_WAIT, the seconds both runs may take (default 900).

set -euo pipefail

yes=""
usage() {
	echo "usage: scripts/agent-run-check.sh [--yes]" >&2
	exit 2
}
[ $# -le 1 ] || usage
case "${1:-}" in
"") ;;
--yes) yes=1 ;;
*) usage ;;
esac
# The wait, in seconds: digits only (1 to 86400), before anything starts.
wait_runs=${AGENT_CHECK_WAIT:-900}
case "$wait_runs" in
"" | *[!0-9]* | 0*)
	echo "AGENT_CHECK_WAIT must be a whole number of seconds, 1 to 86400" >&2
	exit 2
	;;
esac
[ "${#wait_runs}" -le 5 ] && [ "$wait_runs" -le 86400 ] || {
	echo "AGENT_CHECK_WAIT must be a whole number of seconds, 1 to 86400" >&2
	exit 2
}

cat <<'EOF'
================================================================
  This check sends REAL prompts to Claude Code and to Codex.
  They cost money: each run spends the plan it is signed in with.
  The programs run without your own settings, hooks and connected
  tools, in the throwaway project folder. Codex asks you to sign in
  once, for this check alone.
================================================================
EOF
if [ -z "$yes" ]; then
	read -r -p "Type yes to go on: " answer </dev/tty
	[ "$answer" = yes ] || {
		echo "nothing was done"
		exit 1
	}
fi

# Nothing of the person's Quadit reaches this check: every QUADIT_
# variable is unset (bash's own list of them, no pipeline to fail
# unseen), and none is left.
for v in $(compgen -e); do
	case "$v" in
	QUADIT_*) unset "$v" ;;
	esac
done
for v in $(compgen -e); do
	case "$v" in
	QUADIT_*)
		echo "refused: $v is still set" >&2
		exit 2
		;;
	esac
done

for tool in go curl python3 claude codex; do
	command -v "$tool" >/dev/null || {
		echo "$tool is not on PATH" >&2
		exit 2
	}
done
root=$(cd "$(dirname "$0")/.." && pwd)

case "${HOME:-}" in
/?*) ;;
*)
	echo "refused: HOME is not an absolute folder" >&2
	exit 2
	;;
esac
made=$(mktemp -d "$HOME/.quadit-agent-check.XXXXXX")
[ -n "$made" ] && [ -d "$made" ] && [ ! -L "$made" ] || {
	echo "refused: mktemp made no folder" >&2
	exit 2
}
W=$(cd "$made" && pwd -P)
# The folder is a new one, of this user, right under the home folder (its
# real path, links resolved), and empty.
[ "$(dirname "$W")" = "$(cd "$HOME" && pwd -P)" ] && [ -O "$W" ] && [ -z "$(ls -A "$W")" ] || {
	echo "refused: $W is not a new folder of yours in your home folder" >&2
	exit 2
}
chmod 700 "$W"
data=$W/server
settings=$W/settings
project=$W/project
bin=$W/bin/quadit
# Each made new here, never one already there.
for dir in "$data" "$settings" "$project" "$W/bin"; do
	mkdir "$dir" || {
		echo "refused: $dir could not be made new" >&2
		exit 2
	}
done
export QUADIT_CONFIG=$settings/config.json

server="" stopped=""
# stop_one PID NAME SECONDS: TERM, a wait of SECONDS at most, then KILL.
stop_one() {
	kill -TERM "$1" 2>/dev/null || return 0
	local i=0
	while kill -0 "$1" 2>/dev/null && [ "$i" -lt $(($3 * 2)) ]; do
		sleep 0.5
		i=$((i + 1))
	done
	if kill -0 "$1" 2>/dev/null; then
		echo "$2 (pid $1) did not stop within $3s: killed" >&2
		kill -KILL "$1" 2>/dev/null || :
	fi
	wait "$1" 2>/dev/null || :
}
# stop_all stops the server (which stops its programs) and says in a last
# line what of the check is still alive: the server, and each process
# group it wrote down and did not take off.
stop_all() {
	[ -z "$stopped" ] || return 0
	stopped=1
	local alive=""
	if [ -n "$server" ]; then
		stop_one "$server" "the server" 45
		kill -0 "$server" 2>/dev/null && alive="$alive server:$server"
		server=""
	fi
	local record pid
	for record in "$data"/agents/groups/*.json; do
		[ -f "$record" ] || continue
		pid=$(python3 -c 'import json,sys; print(int(json.load(open(sys.argv[1])).get("pgid") or 0))' "$record" 2>/dev/null || echo 0)
		if [ "$pid" -gt 1 ] && kill -0 -- "-$pid" 2>/dev/null; then
			alive="$alive program-group:$pid"
		fi
	done
	if [ -n "$alive" ]; then
		echo "STILL ALIVE:$alive (stop them by hand)" >&2
	else
		echo "nothing of the check is left running"
	fi
}
logs() {
	echo "logs: $W"
	echo "  the server:     $W/server.log"
	echo "  each run:       $data/agents/logs"
	echo "  the project:    $project"
	echo "  the launches:   $W/launches.log"
}
trap 'stop_all' EXIT
trap 'echo "interrupted" >&2; exit 130' INT
trap 'echo "terminated" >&2; exit 143' TERM
die() {
	echo "FAILED: $*" >&2
	stop_all
	logs
	exit 1
}

# The server finds claude and codex on its PATH: there, first, are
# wrappers of the check's that count the launches. The passive probes
# (--version, --help, auth status, login status) and the sign-in pass straight through;
# any other launch is counted in $W/launches, and the third of each
# program is refused (exit 1, and a line in $W/launches.log): two
# assignments never become more prompts, whatever retries, continuations
# or work the agents make for each other.
wrap=$W/wrap
launches=$W/launches
mkdir "$wrap" "$launches" || die "the wrappers' folders"
for prog in claude codex; do
	real=$(command -v "$prog")
	case "$real" in
	/*) ;;
	*) die "$prog is not found at an absolute path ($real)" ;;
	esac
	{
		printf '#!/usr/bin/env bash\n'
		printf 'real=%q prog=%q count=%q log=%q\n' "$real" "$prog" "$launches" "$W/launches.log"
		cat <<'WRAP'
case "$#:${1:-}:${2:-}" in
"1:--version:" | "1:--help:" | "2:auth:status" | "2:login:status" | "2:auth:login" | "1:login:") exec "$real" "$@" ;;
esac
n=1
until mkdir "$count/$prog.$n" 2>/dev/null; do
	n=$((n + 1))
	[ "$n" -le 100 ] || break
done
if [ "$n" -ge 3 ]; then
	printf '%s: launch %d of %s refused: two at most\n' "$(date '+%F %T')" "$n" "$prog" >>"$log"
	echo "agent check: launch $n of $prog refused: two at most" >&2
	exit 1
fi
printf '%s: launch %d of %s\n' "$(date '+%F %T')" "$n" "$prog" >>"$log"
exec "$real" "$@"
WRAP
	} >"$wrap/$prog"
	chmod 700 "$wrap/$prog"
done

# curl as this check calls it: none of the person's curl settings (-q),
# no proxy, and every call bounded.
c_url() { curl -q --noproxy '*' --connect-timeout 5 --max-time 30 -sf "$@"; }

echo "building quadit into $bin"
(cd "$root" && go build -o "$bin" ./cmd/quadit) || die "the build"

port=4780
while [ "$port" = 4780 ]; do
	port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
done
url="http://127.0.0.1:$port"
PATH="$wrap:$PATH" "$bin" serve --data "$data" --listen "127.0.0.1:$port" --url "$url" >"$W/server.log" 2>&1 &
server=$!
for _ in $(seq 1 40); do
	c_url "$url/healthz" -o /dev/null && break
	sleep 0.5
done
c_url "$url/healthz" -o /dev/null || die "the server did not answer on $url"
# The answer is this server's own: the one started here still runs (no
# other listener took the port), and its first setup, below, is taken.
kill -0 "$server" 2>/dev/null || die "the server started here is not running: something else answers on $url"
echo "the server answers on $url"

# field NAME prints a field of the JSON on standard input (a.b for b in a).
field() {
	python3 -c 'import json,sys
v=json.load(sys.stdin)
for k in sys.argv[1].split("."): v=v[k]
print(v)' "$1"
}
jar=$W/jar
c_url -c "$jar" -H "Origin: $url" -H "Content-Type: application/json" -X POST "$url/api/v1/auth/setup" \
	-d '{"name":"Check Person","email":"person@example.com","password":"correct-horse-battery","workspace_name":"Check"}' >"$W/setup.json" ||
	die "the workspace's setup (a server set up already is not this check's)"
kill -0 "$server" 2>/dev/null || die "the server started here stopped"
[ "$(field workspace.name <"$W/setup.json")" = Check ] || die "the setup was not this check's: $(head -c 300 "$W/setup.json")"
slug=$(field workspace.slug <"$W/setup.json")
token=$(c_url -b "$jar" -H "Origin: $url" -H "Content-Type: application/json" -X POST "$url/api/v1/w/$slug/tokens" \
	-d '{"user":"me","name":"agent check"}' | field token) || die "the person's token"
# The token goes to curl in a file of the check's own, never in its
# arguments.
auth=$W/auth.header
(
	umask 077
	printf 'Authorization: Bearer %s\n' "$token" >"$auth"
)
# api METHOD PATH BODY calls the server as the person signed in.
api() { c_url -b "$jar" -H "Origin: $url" -H "Content-Type: application/json" -X "$1" "$url/api/v1$2" -d "$3"; }
# P runs quadit as the person, with no login file.
P() { QUADIT_URL=$url QUADIT_TOKEN=$token QUADIT_CONFIG=$W/none.json "$bin" "$@"; }

P "do" project.create '{"key":"CHK","name":"Agent check"}' >/dev/null || die "the project"
P "do" agent.create '{"name":"Claude check","handle":"claude-check","program":"claude"}' >/dev/null || die "the Claude Code agent"
P "do" agent.create '{"name":"Codex check","handle":"codex-check","program":"codex"}' >/dev/null || die "the Codex agent"
printf '# Agent check\n' >"$project/README.md"

# asked NAME: standard input is a change that is done at once, or a request
# to the machine that runs the agents: waited for until it is done.
asked() {
	local request state i
	request=$(python3 -c 'import json,sys; print((json.load(sys.stdin).get("request") or {}).get("id") or "")') || return 1
	[ -n "$request" ] || return 0
	for i in $(seq 1 60); do
		c_url -b "$jar" "$url/api/v1/host-requests/$request" >"$W/request.json" || return 1
		state=$(field request.state <"$W/request.json") || return 1
		case "$state" in
		"done") return 0 ;;
		refused)
			echo "$1 was refused: $(head -c 500 "$W/request.json")" >&2
			return 1
			;;
		esac
		sleep 0.5
	done
	echo "$1: not answered in 30s" >&2
	return 1
}
api PATCH /admin/agents '{"enabled":true,"paused":false,"parallel":2}' >"$W/agents.json" || die "turning the agents on"
where=$(c_url -b "$jar" "$url/api/v1/w/$slug/agents/host" | field where) || die "where the agents run"
[ "$where" = here ] || die "the agents do not run on this server ($where)"
# signed_out prints, for each program that is not signed in, the command
# that signs it in; it fails when one was not found.
signed_out() {
	api POST /admin/agents/check '{}' | asked "the look for the programs" || return 1
	c_url -b "$jar" "$url/api/v1/admin/agents" | python3 -c '
import json, sys
page = json.load(sys.stdin)
signed = {l["program"] for l in page["logins"] if l["signed_in"]}
for p in page["programs"]:
    if p["program"] in ("claude", "codex"):
        if not p["found"]:
            sys.exit(p["program"] + " was not found")
        if p["program"] not in signed:
            print("  " + p["sign_in_command"])
'
}
while :; do
	missing=$(signed_out) || die "the look for the programs"
	[ -n "$missing" ] || break
	echo
	echo "Sign in, in another terminal, then press Enter here:"
	printf '%s\n' "$missing"
	read -r _ </dev/tty || die "not signed in, and no terminal to wait at"
done
source=$(python3 -c 'import json,sys; print(json.dumps({"expect": None, "path": sys.argv[1], "mode": "in_place"}))' "$project")
api PUT "/w/$slug/projects/CHK/source" "$source" | asked "the project's folder" || die "the project's folder"
echo "the server runs the agents, in $project"

# Each task names a file of its own: one program's file never passes the
# other's task.
claude_task=$(P new CHK "Claude: write the word OK into check-claude.txt and say done" --json | field key) || die "the task for Claude Code"
codex_task=$(P new CHK "Codex: write the word OK into check-codex.txt and say done" --json | field key) || die "the task for Codex"
P assign "$claude_task" @claude-check >/dev/null || die "assigning $claude_task"
P assign "$codex_task" @codex-check >/dev/null || die "assigning $codex_task"
echo "assigned $claude_task to @claude-check and $codex_task to @codex-check; waiting (at most ${wait_runs}s)"

# report KEY prints the task's last run as fields, a unit separator
# (\x1f, never whitespace: an empty field stays one) between each:
# ended (1 or 0), state, reason, runs, replied (1 or 0), the reply's
# start on one line.
report() {
	c_url -H "@$auth" "$url/api/v1/w/$slug/tasks/$1?raw=1" | python3 -c '
import json, sys
page = json.load(sys.stdin)
runs = sorted(page.get("runs") or [], key=lambda r: r["id"])
if not runs:
    print("\x1f".join(["0", "no run yet", "", "0", "0", ""])); sys.exit()
run = runs[-1]
reply = [c["body"] for c in page.get("messages") or [] if c.get("run_id") == run["id"] and (c.get("body") or "").strip()]
ended = run["state"] not in ("requested", "claimed", "running")
one = " ".join((reply[-1] if reply else "").split())[:300]
print("\x1f".join([("1" if ended else "0"), run["state"], run.get("reason") or "", str(len(runs)),
                 ("1" if reply else "0"), one]))
'
}
unanswered=$(printf '0\037unknown: the server did not answer\037\0370\0370\037')
end=$((SECONDS + wait_runs))
while :; do
	c=$(report "$claude_task" || printf '%s' "$unanswered")
	x=$(report "$codex_task" || printf '%s' "$unanswered")
	[ "${c%%$'\x1f'*}" = 1 ] && [ "${x%%$'\x1f'*}" = 1 ] && break
	[ $SECONDS -lt "$end" ] || break
	sleep 5
done

# judge NAME KEY FIELDS FILE says how the task went, and passes (0) only
# when its run is done, it wrote its own file, a regular one, and it has
# a reply.
judge() {
	local ended state reason runs replied reply why=""
	IFS=$'\x1f' read -r ended state reason runs replied reply <<<"$3"
	echo "$1, $2: $state${reason:+ ($reason)}, $runs run(s), reply: ${reply:-none}"
	# Read only as a regular file of its own, never through a link the
	# program could have made.
	if [ -f "$project/$4" ] && [ ! -L "$project/$4" ]; then
		echo "  $4: $(head -c 200 -- "$project/$4")"
	else
		why="$why; $4 is not there as a regular file"
	fi
	[ "$ended" = 1 ] || why="$why; its run did not end within ${wait_runs}s"
	[ "$state" = "done" ] || why="$why; its run is $state, not done"
	[ "$replied" = 1 ] || why="$why; it has no reply"
	if [ -n "$why" ]; then
		echo "  FAILED${why#;}"
		return 1
	fi
	echo "  passed"
}

echo
failed=""
judge "Claude Code" "$claude_task" "$c" check-claude.txt || failed="$failed Claude Code"
judge "Codex" "$codex_task" "$x" check-codex.txt || failed="$failed Codex"
echo
stop_all
logs
claude_sessions="$HOME/.claude/projects/$(printf '%s' "$project" | sed 's/[^A-Za-z0-9]/-/g')"
echo "  sessions:       $claude_sessions (Claude Code), $data/agents/homes/codex/sessions (Codex)"
if [ -n "$failed" ]; then
	echo "the check FAILED for:$failed"
	exit 1
fi
echo "the check passed for both"
