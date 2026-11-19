# Leg 1: Lexer, CST and Printer — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Parse any dhcpd.conf into a concrete syntax tree that prints back byte-identical and attaches every comment as in dhcpres §5.8.

**Architecture:** A lexer turns the bytes into tokens, and every byte belongs to exactly one token (whitespace and comments included). A recursive-descent parser groups those tokens into typed CST structs, and each trivia token gets exactly one owner. The printer writes tokens in tree order. A separate view, `cst.Comments`, classifies each comment by where its owner holds it.

**Tech Stack:** Go 1.27 standard library only; `staticcheck` as a `go tool` dependency.

**Spec:** [docs/design/leg-01-lexer-cst.md](../design/leg-01-lexer-cst.md) (leg notes; read first), within [docs/design/2026-11-19-mooring-design.md](../design/2026-11-19-mooring-design.md) §5.1, §13.

## Global Constraints

- Module `github.com/oraclepython/mooring`; `go 1.27` in `go.mod`; no third-party runtime dependencies.
- Branch `leg/1-lexer-cst`; never commit to `main`; do not push (Dan reviews first).
- Never commit, print or quote anything from `template/` (live file holds the TSIG secret and real host data). Committed fixtures are anonymised or hand-written.
- Error messages never contain source text: position + fixed description only.
- Every exported identifier has a doc comment.
- Gate, all must be clean: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A malformed secret line (`secret "abc…` unterminated) produces an error that does not contain the secret: pinned in Task 1 and Task 2 (`TestErrorsDoNotQuoteSource`).
2. CRLF files and files without a final newline round-trip byte-identical: Task 4 (`crlf.conf`, `TestRoundTripNoFinalNewline`).
3. Non-ASCII and invalid UTF-8 in comments and strings round-trip unchanged: Task 1 (`TestLexBytesUnchanged`) and fuzz.
4. Hostile nesting (`{` × 10 000) fails with a positioned error, not a stack overflow: Task 2 (`TestParseDepthLimit`).
5. A comment after `}` on the same line, and a line holding several statements and a comment, give every comment exactly one attachment: Task 3 (`TestCommentsExactlyOnce`, cases `after-close-brace`, `two-statements-one-line`).

---

### Task 1: Module scaffold and lexer

**Files:**
- Create: `go.mod`, `.gitattributes`, `internal/conf/lexer/token.go`, `internal/conf/lexer/lexer.go`
- Test: `internal/conf/lexer/lexer_test.go`, `internal/conf/lexer/fuzz_test.go`

**Interfaces:**
- Produces:
  - `type Kind uint8` with constants, in this order, `EOF, Space, Newline, Comment, Word, String, LBrace, RBrace, Semi, Comma, LParen, RParen, Equals, Op`; `func (k Kind) String() string` (`"EOF"`, `"Space"`, … the constant names); `func (k Kind) IsTrivia() bool` (Space, Newline, Comment).
  - `type Pos struct{ Offset, Line, Col int }` (offset 0-based; line, col 1-based; col in bytes); `func (p Pos) String() string` → `"line 3, column 7"`.
  - `type Token struct{ Kind Kind; Text string; Pos Pos }`.
  - `type Error struct{ Pos Pos; Msg string }`; `func (e *Error) Error() string` → `"line 3, column 7: unterminated string"`. Also used by the parser.
  - `func Lex(src string) ([]Token, error)`: the last token is always `EOF` (empty text, position at end); error is `*Error`.

- [ ] **Step 1: Scaffold.** `go mod init github.com/oraclepython/mooring`, set `go 1.27`; `go get -tool honnef.co/go/tools/cmd/staticcheck@latest`; `.gitattributes` with the line `testdata/** -text`.

- [ ] **Step 2: Write the failing tests** (table-driven; helper `kinds(toks)` and `texts(toks)` drop the final EOF):

```go
func TestLexTokens(t *testing.T) // cases (input → kind:text sequence):
//  "authoritative;"            → Word:authoritative Semi:;
//  "a  b\t;\n"                 → Word:a Space:"  " Word:b Space:"\t" Semi:; Newline:"\n"
//  "x # c ;\r\n"               → Word:x Space:" " Comment:"# c ;" Space:"\r" Newline:"\n"
//  `s "a\"b;#" t`              → Word:s Space String:`"a\"b;#"` Space Word:t
//  `"a\\"b`                    → String:`"a\\"` Word:b
//  "\"two\nlines\""            → String (one token, contains the newline)
//  "hardware ethernet 00:A0:c9:00:00:00;" → ... Word:00:A0:c9:00:00:00 Semi
//  "secret abc+/==;"           → Word:secret Space Word:abc+/ Equals Equals Semi
//  "ddns-txt=\"v\";"           → Word:ddns-txt Equals String Semi
//  "a{b}c(d,e)"                → Word LBrace Word RBrace Word LParen Word Comma Word RParen
//  "x!=y z~=w q~~r !n ~m"      → Word:x Op:!= Word:y Space Word:z Op:~= Word:w Space Word:q Op:~~ Word:r Space Word:!n Space Word:~m
//  "zone wifi.example.net. {"  → Word:zone Space Word:wifi.example.net. Space LBrace
//  ""                          → (nothing but EOF)

func TestLexPositions(t *testing.T)
// "a;\n\tbb # c\n" : a@{0,1,1} ;@{1,1,2} \n@{2,1,3} \t@{3,2,1} bb@{4,2,2} #@{7,2,5}; EOF@{11,3,1}
// a String spanning a newline advances Line for the token after it.

func TestLexConcatenationIsInput(t *testing.T) // all inputs above: strings.Join(texts incl. EOF) == input

func TestLexBytesUnchanged(t *testing.T)
// inputs with "# Ștefan ü\n", "\"caf\xc3\xa9\"", "# \xff\xfe bad utf8\n", "w\x00x;": concatenation == input; no error

func TestLexUnterminatedString(t *testing.T)
// `key k { secret "abc` → *Error, Pos {15,1,16} (the opening quote), Msg "unterminated string";
// err.Error() does not contain "abc"
```

`fuzz_test.go`: `FuzzLex(f *testing.F)` seeded with the table inputs; for any input where `Lex` returns no error, concatenation equals input, the last token is `EOF`, and positions strictly increase by offset.

- [ ] **Step 3: Run tests to verify they fail.** `go test ./internal/conf/lexer/` → FAIL (undefined: Lex).

- [ ] **Step 4: Implement** `token.go` (types above) and `Lex` in `lexer.go`: a single forward scan over bytes, following the table in the leg notes §2. A `\r` directly before `\n` is never part of a `Comment`.

- [ ] **Step 5: Run tests.** `go test ./internal/conf/lexer/ && go test -fuzz=FuzzLex -fuzztime=30s ./internal/conf/lexer/` → PASS, no crashers.

- [ ] **Step 6: Gate and commit.** Run the gate; `git add go.mod go.sum .gitattributes internal/conf/lexer && git commit -m "lexer: tokens covering every byte (leg 1)"`.

---

### Task 2: CST types, parser and printer

**Files:**
- Create: `internal/conf/cst/cst.go`, `internal/conf/cst/print.go`, `internal/conf/parser/parser.go`
- Test: `internal/conf/parser/parser_test.go`

**Interfaces:**
- Consumes: `lexer.Lex`, `lexer.Token`, `lexer.Pos`, `lexer.Error`, `Kind.IsTrivia`.
- Produces (package `cst`):
  - `type Trivia []lexer.Token`
  - `type Item interface{ Pos() lexer.Pos; item() }`, implemented by `*Statement`, `*Block`, `*CommentGroup`. `Pos()` = position of the first significant token (for `CommentGroup`, its first comment).
  - `type File struct{ Items []Item; End Trivia }`
  - `type Statement struct{ Leading Trivia; Tokens []lexer.Token; Tail Trivia }`. `Tokens` run from the first significant token through `;`, interior trivia included. `func (s *Statement) Words() []lexer.Token` (significant tokens without the `;`); `func (s *Statement) Keyword() string` (first word's text).
  - `type Block struct{ Leading Trivia; Header []lexer.Token; Open lexer.Token; OpenTail Trivia; Body []Item; Closing Trivia; Close lexer.Token; Tail Trivia }`. `Header` runs from the first significant token up to `{`, including trivia before `{`. `func (b *Block) HeaderWords() []lexer.Token`; `func (b *Block) Keyword() string`.
  - `type CommentGroup struct{ Trivia Trivia }`: starts with the leading whitespace and ends with its last `Comment` token.
  - `func Print(f *File) string`
- Produces (package `parser`): `const MaxDepth = 64`; `func Parse(src string) (*cst.File, error)`. The error is `*lexer.Error`.

- [ ] **Step 1: Write the failing tests** in `parser_test.go` (package `parser`):

```go
func TestRoundTrip(t *testing.T) // Print(Parse(in)) == in for each:
//  "", "\n\n", "authoritative;", "authoritative;\n", "a;b;\n",
//  "key rndc-key\n{\n\talgorithm hmac-sha256;\n\tsecret X;\n}\n",
//  "subnet 192.168.10.0 netmask 255.255.255.0{}",
//  "# top\n\nallow bootp; # why\n", "group {\n\tgroup { host h { fixed-address 10.0.0.1; } }\n}\n",
//  "a; # c\n# trailing\n", "x {\n\ty;\n\t# last\n} # after\n"

func TestParseShape(t *testing.T)
//  "a;\nb { c; }\n": 2 items: *Statement Keyword "a"; *Block Keyword "b", Body 1 *Statement "c"
//  "key rndc-key\n{\n}\n": Block.HeaderWords texts == ["key","rndc-key"], Header ends with Newline token
//  "a; # c\nb;": first Statement.Tail == [Space, Comment "# c"]; second Leading == [Newline]
//  "a;   \n": Tail == [Space "   "]; File.End == [Newline]
//  "# one\n\n# two\na;": Items[0] *CommentGroup with one Comment "# one"; Items[1] Statement Leading contains Comment "# two"
//  "x {\n\ty;\n\t# last\n}": Block.Closing contains Comment "# last"
//  "x {\n\t# a\n\n\t# b\n\ty;\n}": inner Statement Leading contains both comments (no CommentGroup inside blocks)

func TestParseErrors(t *testing.T) // Msg and Pos.Line/Col:
//  "}"                → "unexpected }" 1:1
//  "a {\n b;\n"       → "missing } for block" 1:3   (position of the "{")
//  "a b"              → "unterminated statement" 1:1
//  "a; ;"             → "empty statement" 1:4
//  "{ a; }"           → "block without a header" 1:1
//  "a } b;"           → "unexpected } inside a statement" 1:3

func TestParseDepthLimit(t *testing.T)
//  strings.Repeat("g {", 64)+strings.Repeat("}", 64) parses;
//  depth 65 → "blocks nested too deeply" at the 65th "{"; strings.Repeat("{", 10000) → error, no panic

func TestErrorsDoNotQuoteSource(t *testing.T)
//  for `key k { secret "S3CR3T`, `key k { secret S3CR3T`, `secret S3CR3T }`: err.Error() lacks "S3CR3T"

func TestIncludeIsAStatement(t *testing.T) // `include "/etc/x.conf";` → *Statement Keyword "include"
```

- [ ] **Step 2: Run tests to verify they fail.** `go test ./internal/conf/parser/` → FAIL (undefined: Parse).

- [ ] **Step 3: Implement** `cst.go` and `print.go`: `Print` writes `Leading, Tokens, Tail` (statement); `Leading, Header, Open, OpenTail, Body…, Closing, Close, Tail` (block); `Trivia` (group); then `File.End`.

- [ ] **Step 4: Implement `Parse`** in `parser.go`. It follows the leg notes §3. The non-obvious part is how trivia is handed out:
  - After `;`, `{` or `}`, take the **tail**: an optional `Space`, then an optional `Comment`. Stop at anything else, and never take a `Newline`.
  - Between items, collect the run of trivia up to the next significant token, `}` or EOF.
    - **Top level:** split the run. Each comment that is followed by a blank line (`Newline`, optional `Space`, `Newline`) closes a `CommentGroup` that holds the run from its start through that comment. The rest becomes the next item's `Leading`, or `File.End` at EOF.
    - **Inside a block:** do not split. The run becomes the next item's `Leading`, or `Closing` before `}`.
  - A statement or header collects every token (trivia included) up to `;` or `{`. Depth starts at 1 for a top-level block.

- [ ] **Step 5: Run tests.** `go test ./internal/conf/...` → PASS.

- [ ] **Step 6: Gate and commit.** `git add internal/conf/cst internal/conf/parser && git commit -m "cst, parser, printer: byte-identical round trip (leg 1)"`.

---

### Task 3: Comment attachment view

**Files:**
- Create: `internal/conf/cst/comments.go`
- Test: `internal/conf/parser/comments_test.go` (it needs `Parse`, so it lives in the parser package)

**Interfaces:**
- Consumes: Task 2's `cst` types and `parser.Parse`.
- Produces:
  - `type CommentKind uint8` with `Before, Inline, Trailing, Free, Section, Interior`; `String()` → `"before"`, `"inline"`, `"trailing"`, `"free"`, `"section"`, `"interior"`.
  - `type Attached struct{ Kind CommentKind; Comment lexer.Token; Owner cst.Item }`. `Owner` is nil for `Free`.
  - `func (a Attached) String() string` → `"<line>:<col> <kind> <owner> <text>"`, where `<owner>` is `file` or `<keyword>@<line>`. Example: `"5:1 before ddns-updates@6 # DDNS updates"`. The golden files use this format.
  - `func Comments(f *File) []Attached`, in file order (ascending offset).

- [ ] **Step 1: Write the failing tests:**

```go
func TestCommentKinds(t *testing.T) // input → []string of Attached.String():
//  "# a\nx;"                    → ["1:1 before x@2 # a"]
//  "# a\n\nx;"                  → ["1:1 free file # a"]
//  "x; # a\n"                   → ["1:4 inline x@1 # a"]
//  "b { # a\n}"                 → ["1:5 inline b@1 # a"]
//  "b {\n\ty;\n\t# a\n}"        → ["3:2 trailing b@1 # a"]
//  "b {\n} # a"                 → ["2:3 inline b@1 # a"]           (after-close-brace, no OpenTail comment)
//  "b { # a\n} # z"             → ["1:5 inline b@1 # a", "2:3 trailing b@1 # z"]
//  "x;\n# end"                  → ["2:1 free file # end"]
//  "a; b; # c\n"                → ["1:7 inline b@1 # c"]           (two-statements-one-line)
//  "option x \"a\", # c\n \"b\";" → ["1:15 interior option@1 # c"]
//  "####\n# S\nhost h { }"      → ["1:1 section host@3 ####", "2:1 section host@3 # S"]
//  "g {\n####\nhost h { }\n}"   → both "before host@3" (section only at top level)
//  "# x\n####\nhost h { }"      → both "before" (first line is not only '#')

func TestCommentsExactlyOnce(t *testing.T)
// for every input above and the TestRoundTrip inputs from Task 2: len(Comments(f)) ==
// number of Comment tokens from lexer.Lex, and no token offset repeats
```

- [ ] **Step 2: Run tests to verify they fail.** `go test ./internal/conf/parser/ -run Comment` → FAIL.

- [ ] **Step 3: Implement `Comments`** as a walk over the tree, applying the table in the leg notes §5. A comment of only `#` means `strings.Trim(strings.TrimRight(text, " \t"), "#") == ""`.

- [ ] **Step 4: Run tests.** `go test ./internal/conf/...` → PASS.

- [ ] **Step 5: Gate and commit.** `git commit -m "cst: comment attachment as dhcpres §5.8 (leg 1)"` (add the two files).

---

### Task 4: Grammar fixtures and parse fuzzing

**Files:**
- Create: `testdata/conf/features.conf`, `testdata/conf/features.comments.golden`, `testdata/conf/crlf.conf`
- Test: `internal/conf/parser/fixtures_test.go`, `internal/conf/parser/fuzz_test.go`

**Interfaces:**
- Consumes: `parser.Parse`, `cst.Print`, `cst.Comments`, `Attached.String`.
- Produces: the test helper `func checkFixture(t *testing.T, name string)` in `fixtures_test.go`. It reads `../../../testdata/conf/<name>.conf`, checks the round trip and the exactly-once count, and compares the `Comments` lines (newline-joined) with `<name>.comments.golden`. The golden file is rewritten when the test runs with `-update` (`var update = flag.Bool("update", false, "rewrite golden files")`). Task 5 reuses this helper.

- [ ] **Step 1: Write `features.conf`.** It is hand-written, aims to be valid dhcpd 4.4.3-P1, and includes at least:
  - a global block with several statements on one line;
  - `key` with a bare base64 `secret` that contains `+/=`;
  - `failover peer "p" { … }`;
  - `class "c" { match if substring (option vendor-class-identifier, 0, 4) = "MSFT"; }` and `subclass "c" 1:aa:bb:cc:dd:ee:ff;`;
  - `shared-network "s" { subnet … { pool { failover peer "p"; deny members of "c"; range …; } } }`;
  - nested `group { group { host … } }`;
  - `if … { } elsif … { } else { }` using `!=`, `~=` and `~~` and `and`/`or`/`not`;
  - `on commit { set x = concat("a\"b", "\\"); }`;
  - a multi-line `option domain-search` with an interior comment;
  - a string spanning two lines;
  - an empty block `{}`;
  - `include "/etc/dhcp/extra.conf";`;
  - one comment of every kind from Task 3, including a `####` section group before a top-level `host`.

  Use only invented names and documentation addresses (192.0.2.0/24, 198.51.100.0/24).

- [ ] **Step 2: Write `crlf.conf`.** Use about 10 lines with `\r\n` endings (make it with `printf`). Include a comment, a block and a final `\r\n`.

- [ ] **Step 3: Write the tests:**

```go
func TestFixtureFeatures(t *testing.T) { checkFixture(t, "features") }
func TestFixtureCRLF(t *testing.T)     // round trip + exactly-once for crlf.conf; a Comment's Text never ends in "\r"
func TestRoundTripNoFinalNewline(t *testing.T) // features.conf with its final "\n" stripped round-trips
```

`fuzz_test.go`: `FuzzParse` seeded with every `testdata/conf/*.conf` and the Task 2 inputs. For any input where `Parse` returns no error: `Print` gives the input back and `Comments` is exactly-once. On error: no panic, and `Pos.Offset` is within `[0, len(input)]`.

- [ ] **Step 4: Generate the golden file and review it by eye.** `go test ./internal/conf/parser/ -run Features -update`. Read `features.comments.golden` line by line against the leg notes §5. Every comment must have the kind you intended when writing the fixture.

- [ ] **Step 5: Run tests.** `go test ./internal/conf/... && go test -fuzz=FuzzParse -fuzztime=60s ./internal/conf/parser/` → PASS, no crashers.

- [ ] **Step 6: Gate and commit.** `git add testdata internal/conf/parser && git commit -m "testdata: full-grammar and CRLF fixtures, parse fuzzing (leg 1)"`.

---

### Task 5: Anonymiser, ns10 fixture, live round trip

**Files:**
- Create: `tools/anonymise/anonymise.go`, `tools/anonymise/main.go`, `testdata/conf/ns10-anon.conf`, `testdata/conf/ns10-anon.comments.golden`
- Test: `tools/anonymise/anonymise_test.go`, `tools/anonymise/fixture_test.go`, `internal/conf/parser/live_test.go`, add `TestFixtureNS10` to `fixtures_test.go`

**Interfaces:**
- Consumes: `lexer.Lex`, `parser.Parse`, `cst.Print`, `cst.Comments`, `checkFixture`.
- Produces: `func Anonymise(src, siteDomain string) (string, error)` (package `main`). Command line: `go run ./tools/anonymise -domain <site domain> <in> <out>`. The site domain is **only ever a flag**, never written into code, tests or commits.

- [ ] **Step 1: Write the failing tests** in `anonymise_test.go`, using synthetic input only:

```go
func TestAnonymiseRules(t *testing.T) // input → output:
//  host names: "host alpha {\n\toption host-name \"alpha\";\n\tddns-hostname \"alpha\";\n}\nhost beta { }\n"
//     → "host host001 {\n\toption host-name \"host001\";\n\tddns-hostname \"host001\";\n}\nhost host002 { }\n"
//  MACs: "hardware ethernet AA:BB:CC:00:11:22;" twice + "hardware ethernet aa:bb:cc:00:11:33;"
//     → first two "02:00:00:00:00:01" in upper case hex (same MAC → same value), third "02:00:00:00:00:02"
//  client ID string: `option dhcp-client-identifier "x-1";` → `"client-001"`;
//     colon hex `option dhcp-client-identifier 1:aa:bb:cc:dd:ee:ff;` → `1:02:00:00:00:00:01` (first octet kept, others from the MAC rule)
//  ddns-txt: `ddns-txt = "31abcdef";` → `ddns-txt = "txt-001";`
//  secret: "secret abc+/==;" and "secret [REDACTED];" → "secret TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs;"
//  domain (siteDomain "corp.test"): `zone wifi.corp.test. {` → `zone wifi.example.net. {`; `"a.corp.test"` → `"a.example.net"`
//  comments: "# Bob's phone\n" → "# comment 1\n"; "#####\n" unchanged
//  everything else (IPs, keywords, whitespace) byte-identical

func TestAnonymiseKeepsStructure(t *testing.T)
// for features.conf: Anonymise output parses, Print round-trips, and the sequence of
// cst item kinds/keywords and Comment-token count equals the input's
```

`fixture_test.go`: `TestFixtureIsAnonymised`. It globs `../../template/live/*.conf` and skips when nothing matches. From each live file it collects, using the lexer:
- host names (the word after `host`);
- MAC words;
- client-identifier values;
- `ddns-txt` values;
- the words after `secret`;
- the text of every comment that is not only `#`;
- the site domain: the last two labels of `option domain-name`.

It then splits every `Word`/`String`/`Comment` text of `ns10-anon.conf` into atoms on `[^A-Za-z0-9:-]`, lowercases them, and asserts that no collected value appears (whole values for MACs and IDs, atoms otherwise). A failure reports the **category and fixture line only, never the value**.

`live_test.go`: `TestLiveRoundTrip`. It globs `../../../template/live/*.conf`, skips when nothing matches, and for each file checks `Print(Parse(src)) == src` and the exactly-once count. On a mismatch it fails with `fmt.Sprintf("%s: first difference at byte %d (line %d)", filepath.Base(path), off, line)`, and never with content.

- [ ] **Step 2: Run tests to verify they fail.** `go test ./tools/anonymise/` → FAIL (undefined: Anonymise).

- [ ] **Step 3: Implement `Anonymise`.** It rewrites only `Text` of `Word`, `String` and `Comment` tokens and decides from the statement context (the keyword and the previous word). Host names are mapped in a first pass over all `host` headers, so names used before their `host` block map consistently. `main.go` reads, anonymises, then re-parses the output and checks the round trip before writing; it exits non-zero without writing on any failure.

- [ ] **Step 4: Run tests.** `go test ./tools/anonymise/ ./internal/conf/...` → PASS.

- [ ] **Step 5: Live round trip.** `go test ./internal/conf/parser/ -run Live -v` → PASS for both files in `template/live/` (not SKIP). Paste only the PASS/SKIP lines into reports.

- [ ] **Step 6: Make the fixture.** Get the domain from `option domain-name` in the sanitized live file without printing it, then run `go run ./tools/anonymise -domain "$DOMAIN" template/live/dhcpd.20261119T155359Z.sanitized.conf testdata/conf/ns10-anon.conf`. Then `go test ./tools/anonymise/ -run FixtureIsAnonymised -v` → PASS (not SKIP).

- [ ] **Step 7: Golden.** Add `func TestFixtureNS10(t *testing.T) { checkFixture(t, "ns10-anon") }`; run with `-update`. Check `ns10-anon.comments.golden` against leg notes §5. It must have 8 lines: 2 `before` (a global statement each), 4 `section` (two hosts, 2 each), and 2 `before` inside host blocks. Run again without `-update` → PASS.

- [ ] **Step 8: Gate and commit.** Before `git add`, run `git status --short` and confirm that nothing under `template/` is staged. `git add tools testdata/conf/ns10-anon.* internal/conf/parser && git commit -m "anonymised ns10 fixture, live round trip (leg 1)"`.

---

### Task 6: Leg close-out

**Files:**
- Modify: `README.md` (add a "Development" section)
- Modify: `docs/design/leg-01-lexer-cst.md` (Status line)

- [ ] **Step 1: README.** Add a "Development" section that lists the gate commands from Global Constraints, the fuzz commands from Tasks 1 and 4, `go run ./tools/anonymise -domain <d> <in> <out>`, and the note that `TestLiveRoundTrip` / `TestFixtureIsAnonymised` run only where `template/live/` exists.

- [ ] **Step 2: Full verification.** Run the gate, then `go test -count=1 -v ./... 2>&1 | grep -E '^(--- |ok|FAIL|PASS)'`. Every test must PASS, and the two live-dependent tests must show PASS, not SKIP.

- [ ] **Step 3: Status and commit.** Set the leg notes' Status to "built, awaiting Dan's review", then `git commit -m "leg 1: README development notes, status"`. Stop here: summarise for Dan what was built and how it was verified, and ask for review. Do not push or start leg 2.
