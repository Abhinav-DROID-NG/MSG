#!/usr/bin/env bash
# End-to-end test: builds msgd and msg, starts msgd on a random port with a
# temporary database, and drives two real msg processes (alice and bob, each
# with its own MSG_HOME) through every command in the CLI table.
set -euo pipefail

cd "$(dirname "$0")/.."
WORK="$(mktemp -d "${TMPDIR:-/tmp}/msg-e2e.XXXXXX")"
MSGD_PID=""

cleanup() {
	if [[ -n "$MSGD_PID" ]] && kill -0 "$MSGD_PID" 2>/dev/null; then
		kill "$MSGD_PID" 2>/dev/null || true
		wait "$MSGD_PID" 2>/dev/null || true
	fi
	rm -rf "$WORK"
}
trap cleanup EXIT

pass=0
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { pass=$((pass + 1)); echo "ok   $*"; }

echo "== building"
mkdir -p "$WORK/bin"
CGO_ENABLED=0 go build -trimpath -o "$WORK/bin/msgd" ./cmd/msgd
CGO_ENABLED=0 go build -trimpath -o "$WORK/bin/msg" ./cmd/msg
MSGD="$WORK/bin/msgd"
MSG="$WORK/bin/msg"

echo "== starting msgd"
"$MSGD" serve -db "$WORK/msgd.db" -listen 127.0.0.1:0 >"$WORK/msgd.log" 2>&1 &
MSGD_PID=$!
for _ in $(seq 1 100); do
	grep -q 'msg=listening' "$WORK/msgd.log" && break
	sleep 0.1
done
ADDR="$(grep -o 'addr=127\.0\.0\.1:[0-9]*' "$WORK/msgd.log" | head -1 | cut -d= -f2)"
[[ -n "$ADDR" ]] || { cat "$WORK/msgd.log"; fail "msgd did not start"; }
SERVER="http://$ADDR"
echo "msgd listening on $SERVER"

# Passwords come from files, never from arguments or plain variables.
printf 'alice correct horse\n' >"$WORK/alice.pw"
printf 'bob correct horse\n' >"$WORK/bob.pw"
export XDG_RUNTIME_DIR="$WORK/run" NO_COLOR=1

# run USER ARGS... : runs msg as USER, output in $OUT, exit code in $CODE.
run() {
	local user="$1"
	shift
	set +e
	OUT="$(MSG_HOME="$WORK/$user" MSG_PASSWORD_FILE="$WORK/$user.pw" "$MSG" "$@" 2>&1 </dev/null)"
	CODE=$?
	set -e
}

# expect CODE PATTERN USER ARGS...
expect() {
	local want="$1" pattern="$2"
	shift 2
	run "$@"
	[[ "$CODE" == "$want" ]] || fail "msg ${*:2} as $1: exit $CODE, want $want; output: $OUT"
	grep -qE -- "$pattern" <<<"$OUT" || fail "msg ${*:2} as $1: output does not match /$pattern/: $OUT"
	ok "$1: msg ${*:2}"
}

echo "== version and help"
expect 0 '^msg ' alice version
expect 0 'register +Create an account' alice help
run alice help
cmds="$(grep -cE '^  (register|login|find|add|contacts|send|read|chat|history|logout|version|help) ' <<<"$OUT")"
[[ "$cmds" == 12 ]] || fail "help lists $cmds of 12 commands"
ok "help lists exactly the 12 commands"
expect 0 'Usage: msg send' alice help send

echo "== accounts"
expect 0 'Registered alice' alice register --server "$SERVER" alice
expect 0 'Registered bob' bob register --server "$SERVER" bob
[[ "$(stat -c %a "$WORK/alice/keystore.json" 2>/dev/null || stat -f %Lp "$WORK/alice/keystore.json")" == 600 ]] || fail "keystore mode"
ok "keystore is mode 0600"
grep -q 'mst_' "$WORK/alice/keystore.json" && fail "token stored in the clear"
ok "token is not stored in the clear"

echo "== contacts"
expect 0 'fingerprint: [0-9a-f]{4}( [0-9a-f]{4}){7}' alice find bob
expect 1 'not in your contacts' alice send bob "too early"
expect 0 'No contacts yet' alice contacts
expect 0 'Added bob' alice add bob
expect 0 '^bob ' alice contacts

echo "== messaging while bob is offline"
expect 0 'Sent to bob' alice send bob "hello bob"
set +e
OUT="$(printf 'line one\nline two\n' | MSG_HOME="$WORK/alice" MSG_PASSWORD_FILE="$WORK/alice.pw" "$MSG" send bob - 2>&1)"
CODE=$?
set -e
[[ "$CODE" == 0 ]] || fail "send from stdin: $OUT"
ok "alice: msg send bob - (stdin)"

echo "== offline delivery"
expect 0 'alice: hello bob' bob read
grep -q 'line two' <<<"$OUT" || fail "multi-line message missing"
expect 0 'No new messages' bob read

echo "== history"
expect 0 'alice: hello bob' bob history alice
expect 0 'alice: hello bob' alice history bob -n 5

echo "== chat"
expect 0 'Added alice' bob add alice
set +e
OUT="$(printf 'hi from chat\n/quit\n' | MSG_HOME="$WORK/bob" MSG_PASSWORD_FILE="$WORK/bob.pw" "$MSG" chat alice 2>&1)"
CODE=$?
set -e
[[ "$CODE" == 0 ]] || fail "chat: $OUT"
grep -q 'Chatting with alice' <<<"$OUT" && grep -q 'alice: hello bob' <<<"$OUT" || fail "chat output: $OUT"
ok "bob: msg chat alice (shows history, sends a line)"

echo "== read --follow"
MSG_HOME="$WORK/alice" MSG_PASSWORD_FILE="$WORK/alice.pw" "$MSG" read --follow >"$WORK/follow.out" 2>&1 </dev/null &
FOLLOW_PID=$!
sleep 1
expect 0 'Sent to alice' bob send alice "live message"
for _ in $(seq 1 100); do
	grep -q 'live message' "$WORK/follow.out" && break
	sleep 0.1
done
kill -INT "$FOLLOW_PID"
wait "$FOLLOW_PID" || true
grep -q 'bob: hi from chat' "$WORK/follow.out" || fail "follow missed the chat line: $(cat "$WORK/follow.out")"
grep -q 'bob: live message' "$WORK/follow.out" || fail "follow missed the live message: $(cat "$WORK/follow.out")"
ok "alice: msg read --follow"

echo "== logout and login"
expect 0 'Logged out' alice logout
expect 3 'not logged in' alice contacts
expect 0 'Logged in as alice' alice login alice
expect 0 'bob: live message' alice history bob
expect 0 'Logged out' bob logout

echo "== failure modes"
expect 2 'unknown command' alice frobnicate
expect 3 'single-device' carol login carol
kill "$MSGD_PID"
wait "$MSGD_PID" 2>/dev/null || true
MSGD_PID=""
expect 4 'cannot reach the server' alice contacts
grep -q 'mst_' "$WORK/msgd.log" && fail "token in server log"
grep -qi 'correct horse' "$WORK/msgd.log" && fail "password in server log"
ok "no secrets in the server log"

echo
echo "e2e: all $pass checks passed"
