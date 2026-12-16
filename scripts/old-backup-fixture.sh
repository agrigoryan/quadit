#!/usr/bin/env bash
# Makes the backup of Quadit 0.12.1 that "quadit import-old" is tested with
# (internal/importold/testdata): builds the tag from a copy of its files
# (git archive), runs it on a free port with a data folder of its own, fills it through
# its command line and its API, stops it and takes "quadit backup". No agent
# program is started: the agents are rows the old server keeps, and what
# they do is done with their tokens.
#
#   ./scripts/old-backup-fixture.sh
#
# It writes quadit-0.12.1.tar.gz and secret.key (the install secret that
# sealed the archive's secrets) into internal/importold/testdata, and leaves
# the old binary, its data and everything it made in
# .tmp/old-backup-fixture.* to look at; nothing else is written.
set -euo pipefail

TAG=v0.12.1
ROOT=$(git rev-parse --show-toplevel)
OUT=$ROOT/internal/importold/testdata
mkdir -p "$ROOT/.tmp" "$OUT"
WORK=$(mktemp -d "$ROOT/.tmp/old-backup-fixture.XXXXXX")
SRC=$WORK/src
Q=$WORK/quadit
DATA=$WORK/data
SERVER=

# Nothing of a real install is touched: no QUADIT_* from this shell, and
# a home, temporary folder and build cache of its own for all it runs (the
# old binary's logins and settings, its backup's temporary file). The
# module cache is shared: it is only read, and filled from the network if
# a module is missing.
for v in $(env | grep -o '^QUADIT_[A-Z0-9_]*'); do unset "$v"; done
export GOMODCACHE=${GOMODCACHE:-$(go env GOMODCACHE)}
export HOME=$WORK/home TMPDIR=$WORK/tmp GOCACHE=$WORK/gocache GOPATH=$WORK/gopath
export QUADIT_CONFIG=$WORK/home/login.json
mkdir -p "$HOME" "$TMPDIR" "$GOCACHE" "$GOPATH"
old() { "$Q" "$@"; }

stop() {
	if [ -n "$SERVER" ]; then
		kill -TERM "$SERVER" 2>/dev/null || true
		wait "$SERVER" 2>/dev/null || true
		if kill -0 "$SERVER" 2>/dev/null; then
			echo "the old server ($SERVER) did not stop" >&2
			exit 1
		fi
		SERVER=
	fi
}
trap stop EXIT

mkdir -p "$SRC" "$DATA"
git -C "$ROOT" archive "$TAG" | tar -x -C "$SRC"
(cd "$SRC" && go build -ldflags "-X main.version=${TAG#v}" -o "$Q" ./cmd/quadit)

PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
[ "$PORT" != 4780 ] || { echo "got port 4780; run it again" >&2; exit 1; }
B=http://127.0.0.1:$PORT
# The binary itself runs in the background, so that $! is its own id: it
# is what stop signals and waits for.
"$Q" serve --data "$DATA" --listen "127.0.0.1:$PORT" >"$WORK/server.log" 2>&1 &
SERVER=$!
ready=
for _ in $(seq 100); do
	kill -0 "$SERVER" 2>/dev/null || break
	if curl -sf "$B/api/v1/auth/config" >/dev/null; then
		ready=1
		break
	fi
	sleep 0.2
done
[ -n "$ready" ] || { echo "the old server did not start; see $WORK/server.log" >&2; exit 1; }

JAR=$WORK/jar
uuid() { uuidgen | tr '[:upper:]' '[:lower:]'; }
# api METHOD PATH [JSON]: a call as the owner, signed in; prints the answer.
api() {
	local out
	out=$(curl -s -w '\n%{http_code}' -b "$JAR" -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' -X "$1" "$B$2" ${3:+-d "$3"})
	[[ ${out##*$'\n'} == 2* ]] || { echo "failed: $* -> ${out%$'\n'*}" >&2; exit 1; }
	printf '%s' "${out%$'\n'*}"
}
# change WORKSPACE TYPE ARGS: one change as the owner.
change() { api POST "/api/v1/w/$1/changes" "{\"id\":\"$(uuid)\",\"type\":\"$2\",\"args\":$3}" >/dev/null; }
# as TOKEN WORKSPACE quadit-args...: the old command line as a member.
as() { local tok=$1 ws=$2; shift 2; QUADIT_URL=$B QUADIT_TOKEN=$tok old --workspace="$ws" "$@"; }
token() { api POST "/api/v1/w/$1/tokens" "{\"user\":\"$2\",\"name\":\"fixture\"}" | jq -r .token; }
png() { python3 -c 'import struct,sys,zlib
w,h=8,8
def chunk(t,d): return struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)&0xffffffff)
rows=b"".join(b"\0"+bytes([200,60,40])*w for _ in range(h))
sys.stdout.buffer.write(b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB",w,h,8,2,0,0,0))+chunk(b"IDAT",zlib.compress(rows))+chunk(b"IEND",b""))' >"$1"; }

# People: the owner, who runs the install; Bea, a member of Games; Cy, a
# member of Music only, which --workspace games leaves out (Dee and Eve
# come at the end).
curl -sf -c "$JAR" -H 'Content-Type: application/json' -X POST "$B/api/v1/auth/setup" \
	-d '{"name":"Ada","email":"ada@example.com","password":"ada long password","workspace_name":"Games"}' >/dev/null
api POST /api/v1/workspaces '{"name":"Music","slug":"music"}' >/dev/null
invite() { # WORKSPACE EMAIL NAME PASSWORD
	local link
	link=$(api POST "/api/v1/w/$1/invites" "{\"email\":\"$2\",\"role\":\"member\"}" | jq -r '.token // .link')
	curl -sf -H 'Content-Type: application/json' -X POST "$B/api/v1/auth/invite/${link##*/}" \
		-d "{\"name\":\"$3\",\"email\":\"$2\",\"password\":\"$4\"}" >/dev/null
}
invite games bea@example.com "Bea" "bea long password"
invite music cy@example.com "Cy" "cy long password"

# Bea signs in with two steps: a code from an app (its secret sealed) and
# recovery codes. Her session stays signed in for what she does below.
BEA_JAR=$WORK/bea-jar
bea() { curl -sf -b "$BEA_JAR" -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' -X "$1" "$B$2" ${3:+-d "$3"}; }
curl -sf -c "$BEA_JAR" -H 'Content-Type: application/json' -X POST "$B/api/v1/auth/login" -d '{"email":"bea@example.com","password":"bea long password"}' >/dev/null
TOTP=$(bea POST /api/v1/auth/totp/start | jq -r .secret)
CODE=$(python3 -c 'import base64,hmac,hashlib,struct,sys,time
s=sys.argv[1]; k=base64.b32decode(s+"="*(-len(s)%8))
h=hmac.new(k,struct.pack(">Q",int(time.time())//30),hashlib.sha1).digest(); o=h[-1]&15
print("%06d"%((struct.unpack(">I",h[o:o+4])[0]&0x7fffffff)%1000000))' "$TOTP")
bea POST /api/v1/auth/totp/enable "{\"code\":\"$CODE\"}" >/dev/null

# The install's mail, its password sealed.
api PUT /api/v1/admin/settings/mail '{"host":"smtp.example.com","port":587,"username":"quadit","password":"mail-s3cr3t","from":"quadit@example.com"}' >/dev/null

# Games: two projects, labels, an epic.
change games project.create '{"key":"SVA","name":"Samurai vs Alien"}'
change games project.create '{"key":"OPS","name":"Operations"}'
change games label.create '{"name":"art","color":"#ec4899","project":"SVA"}'
change games epic.create '{"project":"SVA","name":"Boss fight"}'

# An agent Bea answers for, and its token.
change games agent.create '{"name":"Artist","handle":"artist","responsible":"@bea","description":"Sprites and effects"}'
ARTIST=$(token games @artist)

# Tasks with sub-tasks and a relation.
change games task.create '{"project":"SVA","title":"Boss explosion effect","assignee":"@artist","labels":["art"],"epic":"Boss fight","description":"When the boss dies it should feel **big**."}'
change games task.create '{"project":"SVA","title":"Boss attack patterns","assignee":"@bea"}'
change games task.create '{"project":"SVA","parent":"SVA-2","title":"Phase 2: laser sweep"}'
change games task.create '{"project":"SVA","parent":"SVA-2","title":"Phase 3: summon drones","status":"Done"}'
change games task.create '{"project":"OPS","title":"Set up the build machine"}'
change games task.create '{"project":"OPS","title":"Old notes"}'
change games relation.add '{"task":"SVA-1","type":"blocked_by","other":"SVA-2"}'

# A helper the agent makes for its task, and a listener the agent holds.
as "$ARTIST" games take SVA-1 >/dev/null
as "$ARTIST" games "do" agent.create '{"name":"Artist helper","handle":"artist-helper","task":"SVA-1"}' >/dev/null
curl -sf -H "Authorization: Bearer $ARTIST" "$B/api/v1/w/games/listen?wait=0&by=a+chat" >/dev/null

# A thread, a result with evidence, a file on the task.
png "$WORK/boss.png"
as "$ARTIST" games comment SVA-1 "First pass of the explosion is up." >/dev/null
FIRST=$(api GET "/api/v1/w/games/tasks/SVA-1" | jq -r '[.comments[] | select(.body | startswith("First pass"))][0].id')
as "$ARTIST" games reply "$FIRST" "Looks right at 1x; trying 2x next." >/dev/null
as "$ARTIST" games attach SVA-1 "$WORK/boss.png" >/dev/null
as "$ARTIST" games result SVA-1 "The explosion is in." checked="plays at 1x and 2x" not_verified="on a slow phone" >/dev/null

# Decisions: an answered choice, an open choice, an open approval.
as "$ARTIST" games ask SVA-1 "Ring or burst?" option="Ring" option="Burst" recommended=2 why="reads best small" ask=@bea >/dev/null
CHOICE=$(api GET "/api/v1/w/games/tasks/SVA-1" | jq -r '.decisions[] | select(.question == "Ring or burst?")')
bea POST /api/v1/w/games/changes \
	"{\"id\":\"$(uuid)\",\"type\":\"decision.pick\",\"args\":{\"id\":\"$(jq -r .id <<<"$CHOICE")\",\"option\":\"$(jq -r '.options[1].id' <<<"$CHOICE")\"}}" >/dev/null
as "$ARTIST" games ask SVA-2 "Three phases or two?" option="Three" option="Two" ask=@ada >/dev/null
as "$ARTIST" games approval OPS-1 "Delete the old notes?" action=task.delete args='{"id":"OPS-2"}' ask=@ada >/dev/null

# Pages: a page with a comment on its words, a private page, an agent's
# memory, a database with a property and a view.
PAGE=$(uuid)
change games doc.create "{\"id\":\"$PAGE\",\"title\":\"Boss design\",\"markdown\":\"The boss has three phases and a laser.\"}"
BLOCK=$(api GET "/api/v1/w/games/docs/$PAGE" | jq -r '.blocks[0].id')
change games comment.create "{\"doc\":\"$PAGE\",\"block\":\"$BLOCK\",\"quote\":\"three phases\",\"body\":\"Two may be enough.\"}"
change games doc.create '{"title":"Ada private notes","markdown":"Only for me.","private":true}'
curl -sf -H "Authorization: Bearer $ARTIST" -H 'Content-Type: application/json' -X POST "$B/api/v1/w/games/memory" \
	-d '{"title":"Explosions","markdown":"Bea likes bursts.","mode":"append"}' >/dev/null
DB=$(uuid)
change games doc.create "{\"id\":\"$DB\",\"title\":\"Sprites\",\"kind\":\"database\"}"
change games property.create "{\"database\":\"$DB\",\"name\":\"Frames\",\"type\":\"number\"}"
change games dbview.create "{\"database\":\"$DB\",\"name\":\"Board\",\"type\":\"board\"}"

# A custom emoji, a vault secret, a webhook with its signing secret.
png "$WORK/party.png"
as "$ARTIST" games emoji add party "$WORK/party.png" >/dev/null 2>&1 || {
	FILE=$(curl -sf -b "$JAR" -H 'Sec-Fetch-Site: same-origin' -X POST --data-binary @"$WORK/party.png" "$B/api/v1/w/games/files?name=party.png" | jq -r .id)
	change games emoji.create "{\"name\":\"party\",\"file\":\"$FILE\"}"
}
change games secret.set '{"name":"DEPLOY_TOKEN","value":"s3cr3t","hosts":["api.example.com"]}'
# Its address does not resolve (.invalid): nothing is ever delivered.
change games webhook.create '{"name":"Chat","url":"https://hooks.invalid/quadit","secret":"hook-s3cr3t","active":true}'

# The trash: a task and a page.
change games task.create '{"project":"OPS","title":"A mistake"}'
change games task.delete '{"id":"OPS-3"}'
GONE=$(uuid)
change games doc.create "{\"id\":\"$GONE\",\"title\":\"Scratch\"}"
change games doc.delete "{\"id\":\"$GONE\"}"

# Music: Cy's own task.
change music project.create '{"key":"MUS","name":"Soundtrack"}'
change music task.create '{"project":"MUS","title":"Boss theme"}'

# One row of each table the old API makes that the lines above do not,
# after them so that the keys above stay as they are.
ADA=$(api GET /api/v1/auth/me | jq -r '.user.id // .id')
change games milestone.create '{"epic":"Boss fight","name":"Alpha","target_on":"2027-01-15"}'
change games cycle.create '{"project":"SVA","name":"Sprint 1","starts_on":"2026-12-01","ends_on":"2026-12-14"}'
change games view.create '{"name":"Art board","project":"SVA","layout":"board","query":{}}'
change games template.create '{"project":"SVA","name":"Bug","title":"Bug: ","description":"Steps to reproduce"}'
change games preference.create '{"project":"SVA","body":"Bursts read better than rings at small sizes."}'
change games rule.create "{\"name\":\"Tell Ada of new tasks\",\"match\":{\"event_types\":[\"task.created\"]},\"action\":{\"kind\":\"notify\",\"user_id\":\"$ADA\"}}"
change games doc.snapshot "{\"doc\":\"$PAGE\",\"label\":\"First draft\"}"
change games link.set '{"task":"SVA-1","kind":"url","url":"https://example.com/spec","title":"Spec"}'
# A reference from one task's thread to another.
as "$ARTIST" games comment SVA-1 "The timing waits on SVA-2." >/dev/null
# A task moved to another project: its old key still finds it.
change games task.create '{"project":"OPS","title":"Laser sound"}'
change games task.move '{"id":"OPS-4","project":"SVA"}'
# A resource: the agent held it and let it go; Bea holds it now.
change games resource.create '{"name":"staging","description":"The staging server"}'
as "$ARTIST" games "do" resource.acquire '{"resource":"staging","task":"SVA-1","note":"deploy"}' >/dev/null
as "$ARTIST" games "do" resource.release '{"resource":"staging"}' >/dev/null
bea POST /api/v1/w/games/changes "{\"id\":\"$(uuid)\",\"type\":\"resource.acquire\",\"args\":{\"resource\":\"staging\",\"note\":\"smoke test\"}}" >/dev/null
# The helper's own open task.
as "$ARTIST" games "do" task.create '{"project":"SVA","title":"Debris particles","assignee":"@artist-helper"}' >/dev/null
# Dee, a member of Games no longer; Eve, who made an account and is in no
# workspace.
invite games dee@example.com "Dee" "dee long password"
change games member.remove '{"id":"@dee"}'
api PUT /api/v1/admin/settings/auth.registration 'true' >/dev/null
curl -sf -H 'Content-Type: application/json' -X POST "$B/api/v1/auth/register" \
	-d '{"name":"Eve","email":"eve@example.com","password":"eve long password"}' >/dev/null
api PUT /api/v1/admin/settings/auth.registration 'false' >/dev/null
# A setting turned off.
api PUT /api/v1/admin/settings/auth.passkeys 'false' >/dev/null
# A workspace in the trash whose slug a workspace took after it.
api POST /api/v1/workspaces '{"name":"Arcade","slug":"arcade"}' >/dev/null
change arcade project.create '{"key":"ARC","name":"Cabinet"}'
change arcade workspace.delete '{"confirm":"arcade"}'
api POST /api/v1/workspaces '{"name":"Arcade","slug":"arcade"}' >/dev/null

stop
old backup --data "$DATA" --out "$WORK/quadit-0.12.1.tar.gz" >/dev/null
cp "$WORK/quadit-0.12.1.tar.gz" "$OUT/quadit-0.12.1.tar.gz"
cp "$DATA/secret.key" "$OUT/secret.key"
echo "wrote $OUT/quadit-0.12.1.tar.gz ($(wc -c <"$OUT/quadit-0.12.1.tar.gz") bytes) and its secret.key; the old binary and data are in $WORK"
