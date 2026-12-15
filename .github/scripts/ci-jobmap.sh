#!/bin/sh
# Which ci.yml jobs use each CI helper file (2026-12-15, user: a change to
# one CI script ran all 43 jobs; PR #26 touched only the wolf build scripts).
# Derived from the tree every time ci-changed.sh needs it, so it cannot go
# stale: a checked-in map would need its own staleness test, and that test
# runs in `checks`, which a wrong map could itself leave out.
#
# Prints one line per helper file: "FILE<TAB>JOB JOB..." (ci.yml job ids,
# sorted), or one of
#   @all    used by the gate job (it decides what runs), by ci.yml outside its
#           jobs, or by a .github/actions action file
#   @other  used by no ci.yml job, only by other workflows (release.yml, ...)
#   @none   used by nothing found: local dev tools, deploy/ files deployed
#           by hand (ci-changed.sh: checks only)
# Exit status 1 (and no output) when ci.yml cannot be parsed (no jobs, no
# gate job): ci-changed.sh then runs everything.
#
# Helper files: everything tracked under scripts/, .github/scripts/, build/,
# .github/actions/ and deploy/ (binary ones only as names: they use nothing). Consumers: each ci.yml job (its non-comment lines,
# plus the action.yml of every ./.github/actions/NAME it uses), the other
# workflows together, and every helper file. Full-line # comments do not
# count in workflows and in .sh/.yml/.ps1/.env/.allow files: scripts cite
# other scripts for context ("same as scripts/ios-build.sh"), and counting
# those made every job use nearly every script.
#
# A consumer uses file F when its text names
#   - F's repo path (scripts/x.sh, ./scripts/x.sh, "$root/scripts/x.sh",
#     $here/../.github/scripts/x.sh), not as part of a longer name;
#   - a directory above F, two or more levels below a helper root, as a
#     directory: the name followed by an end of name or by "/" and a
#     non-name character (build/pkcs11/patches/, ".../testdata/wolf-gate/$c");
#     build/pkcs11 or .github/scripts/testdata alone would name everything;
#   - for a helper file in directory D: F's path relative to D
#     (versions.env next to build-module.sh), or a directory above F
#     relative to D: with two or more parts as above (testdata/wolf-gate),
#     with one part only as a path prefix ("$SCRIPT_DIR/patches/"*.c; the
#     bare word "testdata" in a sentence does not count);
# and transitively: a job uses what the files it uses use. Except the gate
# job: the files it names (ci-changed.sh, ci-only.sh, this script) hold path
# RULES, so they are no consumers, and the gate uses only what it names.
# Not seen: a name put together at run time ("test-$x.sh") or a glob over a
# helper root. Such a file is @none unless something names it, and @none
# runs checks only (user 2026-12-15, PR #27); a file named somewhere AND
# built dynamically elsewhere would be missed there (none today; the test
# proves the real map's expectations and that no @none file is named by a
# ci.yml job).
#
# Env: none. Runs from the repo root of the current git tree.
# Tested by scripts/test-ci-changed.sh (fixture repo and the real tree).
set -u

root=$(git rev-parse --show-toplevel 2>/dev/null) || exit 1
cd "$root" || exit 1
[ -f .github/workflows/ci.yml ] || exit 1
dirs="scripts .github/scripts build .github/actions deploy"
# shellcheck disable=SC2086 # fixed directory list
helpers=$(git ls-files $dirs 2>/dev/null) || exit 1
# awk reads only the text files; binary ones (deploy/signer's test APKs) are
# helpers that use nothing. git grep: 1 = no match, more = an error.
# shellcheck disable=SC2086
texts=$(git grep -I -l -e '' -- $dirs 2>/dev/null)
[ $? -le 1 ] || exit 1
[ -n "$texts" ] || [ -z "$helpers" ] || exit 1
others=$(git ls-files .github/workflows 2>/dev/null | grep -v '^\.github/workflows/ci\.yml$') || others=
# shellcheck disable=SC2086 # file lists, no spaces in tracked CI paths
LC_ALL=C awk -v all="$(printf '%s ' $helpers)" '
function isname(c) { return c ~ /[A-Za-z0-9_-]/ }
function isnamedot(c) { return c ~ /[A-Za-z0-9_.-]/ }
# found(t, s, dir): t names s: dir=0 a file path; dir=1 a directory (end of
# name, or "/" and a non-name character); dir=2 only the latter ("patches/"*).
function found(t, s, dir,    p, off, a, b, c) {
	off = 0
	while ((p = index(substr(t, off + 1), s)) > 0) {
		p += off
		a = (p > 1) ? substr(t, p - 1, 1) : ""
		ok = !isname(a)
		if (ok && p > 8 && substr(t, p - 8, 8) == ".github/" && substr(s, 1, 8) != ".github/") ok = 0
		b = substr(t, p + length(s), 1)
		if (ok) {
			if (!dir) { if (!isname(b)) return 1 }
			else if (dir == 1 && !isnamedot(b)) return 1
			else if (b == "/") { c = substr(t, p + length(s) + 1, 1); if (!isnamedot(c)) return 1 }
		}
		off = p
	}
	return 0
}
# uses(t, f, base): t (of a consumer in directory base, "" = repo root) names f.
function uses(t, f, base,    rel, d, n, i, parts, top) {
	if (found(t, f, 0)) return 1
	n = split(f, parts, "/")
	d = parts[1]; below = (d in roots) ? 0 : 1
	for (i = 2; i < n; i++) {
		d = d "/" parts[i]
		if (d in roots) { below = 0; continue }
		# Only directories two or more levels below a helper root:
		# "build/pkcs11" or ".github/scripts/testdata" would be everything.
		if (++below >= 2 && found(t, d, 1)) return 1
	}
	if (base != "" && substr(f, 1, length(base) + 1) == base "/") {
		rel = substr(f, length(base) + 2)
		if (found(t, rel, 0)) return 1
		n = split(rel, parts, "/")
		d = ""
		for (i = 1; i < n; i++) {
			d = (d == "") ? parts[i] : d "/" parts[i]
			if (found(t, d, i >= 2 ? 1 : 2)) return 1
		}
	}
	return 0
}
function dirof(f,    i) { i = match(f, /\/[^\/]*$/); return i ? substr(f, 1, i - 1) : "" }
BEGIN {
	roots["scripts"]; roots[".github"]; roots[".github/scripts"]; roots["build"]; roots[".github/actions"]; roots["deploy"]
	nh = split(all, h, " ")
}
FILENAME == ".github/workflows/ci.yml" {
	if ($0 ~ /^[ \t]*#/) next
	if ($0 ~ /^jobs:[ \t]*$/) { injobs = 1; cur = "_top"; next }
	if (injobs && $0 ~ /^  [A-Za-z0-9_-]+:[ \t]*$/) {
		cur = $0; sub(/^  /, "", cur); sub(/:.*/, "", cur)
		jobs[++nj] = cur; next
	}
	if (cur == "") cur = "_top"
	text[cur] = text[cur] "\n" $0
	next
}
FILENAME ~ /^\.github\/workflows\// { if ($0 !~ /^[ \t]*#/) text["_other"] = text["_other"] "\n" $0; next }
# Helper files: full-line # comments of shell/YAML/PowerShell/env files do
# not count (they cite other scripts for context, which would select all).
FILENAME ~ /\.(sh|bash|ya?ml|ps1|env|allow)$/ && $0 ~ /^[ \t]*#/ { next }
{ text[FILENAME] = text[FILENAME] "\n" $0 }
END {
	if (nj == 0) exit 1
	hasgate = 0
	for (j = 1; j <= nj; j++) if (jobs[j] == "gate") hasgate = 1
	if (!hasgate) exit 1
	# Actions: their action.yml text joins every job (and other workflow) using them.
	for (i = 1; i <= nh; i++) {
		f = h[i]
		if (f !~ /^\.github\/actions\/[^\/]+\/action\.ya?ml$/) continue
		ref = "./" dirof(f)
		for (j = 1; j <= nj; j++) if (index(text[jobs[j]], ref)) text[jobs[j]] = text[jobs[j]] "\n" text[f]
		if (index(text["_other"], ref)) text["_other"] = text["_other"] "\n" text[f]
	}
	# Direct references of every consumer.
	nc = 0
	for (j = 1; j <= nj; j++) { c[++nc] = jobs[j]; base[jobs[j]] = "" }
	c[++nc] = "_top"; base["_top"] = ""
	c[++nc] = "_other"; base["_other"] = ""
	for (i = 1; i <= nh; i++) { c[++nc] = h[i]; base[h[i]] = dirof(h[i]) }
	# The scripts of the gate job (ci-changed.sh, ci-only.sh, this one) name
	# paths as rules, not as uses: they are no consumers, and the gate
	# counts with what it names directly.
	for (i = 1; i <= nh; i++) if (uses(text["gate"], h[i], "") || h[i] == ".github/scripts/ci-jobmap.sh") gatefile[h[i]] = 1
	for (k = 1; k <= nc; k++) {
		if (c[k] in gatefile) continue
		t = text[c[k]]
		if (t == "") continue
		for (i = 1; i <= nh; i++) {
			if (h[i] == c[k]) continue
			if (uses(t, h[i], base[c[k]])) ref1[c[k], h[i]] = 1
		}
	}
	# Transitive closure per top consumer (jobs, _top, _other).
	for (k = 1; k <= nj + 2; k++) {
		top = c[k]
		split("", seen); n = 0
		for (i = 1; i <= nh; i++) if ((top, h[i]) in ref1) { seen[h[i]] = 1; q[++n] = h[i] }
		for (qi = 1; qi <= n && top != "gate"; qi++) {
			g = q[qi]
			for (i = 1; i <= nh; i++) if (!(h[i] in seen) && ((g, h[i]) in ref1)) { seen[h[i]] = 1; q[++n] = h[i] }
		}
		for (f in seen) used[top, f] = 1
	}
	for (i = 1; i <= nh; i++) {
		f = h[i]; out = ""
		if (f ~ /^\.github\/actions\// || (f in gatefile) || (("_top", f) in used) || (("gate", f) in used)) out = "@all"
		else {
			for (j = 1; j <= nj; j++) if ((jobs[j], f) in used) out = out (out == "" ? "" : " ") jobs[j]
			if (out == "") out = (("_other", f) in used) ? "@other" : "@none"
		}
		printf "%s\t%s\n", f, out
	}
}
' .github/workflows/ci.yml $others $texts
