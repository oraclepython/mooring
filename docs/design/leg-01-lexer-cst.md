# Leg 1: lexer, concrete syntax tree, printer — design notes

Status: **built, awaiting Dan's review**, 2026-11-19. Branch `leg/1-lexer-cst`.
Implements §5.1 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)); the task plan
is [docs/plans/leg-01-lexer-cst.md](../plans/leg-01-lexer-cst.md).

The markers are the same as in the leg-0 document: **(Dan)** for Dan's decisions,
**(Claude's call)** for Claude's proposals that Dan has not ruled on. Unmarked text follows from
the architecture.

## 1. Scope

In:

- `internal/conf/lexer`: bytes → tokens, every byte accounted for.
- `internal/conf/cst`: the concrete syntax tree (CST), the printer and the comment-attachment
  view (dhcpres §5.8).
- `internal/conf/parser`: tokens → CST, recursive descent.
- An anonymised fixture of the ns10 file, the tool that makes it, and a
  hand-written fixture that covers the parts of the grammar ns10 does not use.
- The Go module, the quality gate (`go vet`, `staticcheck`, `gofmt -l`,
  `go test`), `.gitattributes`.

Out (later legs): what any keyword means, whether a statement is allowed where it
appears, argument grammar (leg 2–3), parsing an expression's internal structure (leg 4), refusing
`include` (import, leg 6), the typed model (leg 5).

**Accepted when** (architecture §13): the live ns10 file and the anonymised
fixture parse and print back byte-identical, and comments attach as described in
dhcpres §5.8 (§5 below).

## 2. Lexer

Every byte of the input belongs to exactly one token, so concatenating the token
texts gives the input back. This is the property the whole leg rests on,
and a fuzz test checks it (Claude's call).

| Kind | Text |
| --- | --- |
| `Space` | a run of space, tab, `\r`, `\f`, `\v` (never `\n`) |
| `Newline` | one `\n` |
| `Comment` | `#` up to, not including, the end of the line; a `\r` immediately before the `\n` is left out (it becomes `Space`) |
| `String` | `"` … `"` including both quotes; `\` escapes the next byte (so `\"` and `\\` do not end the string); may span lines |
| `LBrace` `RBrace` `Semi` `Comma` `LParen` `RParen` `Equals` | `{` `}` `;` `,` `(` `)` `=` |
| `Op` | `!=`, `~=`, `~~` (dhcp-eval(5) comparison and regex operators) |
| `Word` | a maximal run of any other bytes: stops at whitespace, `"`, `#`, a punctuation byte above, or the start of an `Op` |
| `EOF` | empty, at the end |

Decisions (Claude's calls):

- **Colons, dots, slashes, `+` and `-` belong to words.** `00:a0:c9:00:00:00`,
  `192.168.30.0`, `wifi.example.net.` and `local7` each lex as one word.
  dhcpd's own lexer (`common/conflex.c`) splits on `:` and `.`; Mooring
  leaves those finer splits to the leg 2–4 argument parsers, which
  know what type to expect.
- **`=` is always a token, even inside base64.** A bare
  `secret abc+/==;` lexes as `abc+/`, `=`, `=`, `;`. The tokens are adjacent with no whitespace between them,
  so the CST can join them again; dhcpd's `parse_base64` does the same.
- **A lone `!` or `~` is part of a word.** dhcp-eval spells negation `not`.
- **Bytes are bytes.** No UTF-8 validation and no normalisation. Comments and strings
  that contain non-ASCII or invalid UTF-8 round-trip unchanged.
- **Position** = byte offset (0-based), line (1-based), column (1-based,
  counted in bytes; a tab counts as 1).
- **The only lexical error** is an unterminated string. It is reported at the opening
  quote.

## 3. Concrete syntax tree

Typed Go structs, one per construct; read-only after parsing (Claude's call:
leg 5 renders from the typed model, so nothing edits the CST).

```
File         Items []Item, End Trivia
Item         = *Statement | *Block | *CommentGroup
Statement    Leading Trivia, Tokens []Token (first word … ';', interior trivia included), Tail Trivia
Block        Leading Trivia, Header []Token (first word … before '{', interior trivia included),
             Open Token, OpenTail Trivia, Body []Item, Closing Trivia, Close Token, Tail Trivia
CommentGroup Trivia (free comments: top level, followed by a blank line or end of file)
Trivia       []Token of kinds Space, Newline, Comment
```

**Ownership of trivia** decides both how the file prints and how comments attach:

- `Leading`: everything after the previous item's `Tail` up to the item's first
  token: newlines, indentation and the comments directly before it.
- `Tail` / `OpenTail`: spaces and at most one comment on the **same line**
  after `;`, `{` or `}`. A `Tail` never contains a newline. The newline
  belongs to whatever comes next.
- `Closing`: trivia after the last body item and before `}`.
- `File.End`: trivia after the last item.

The printer writes the tokens in tree order and nothing else. Byte-identity
follows from the lexer property and from every token having exactly one owner, and the round-trip
tests check it.

Structural errors, each reported with its position: `}` with no open block; end of input
inside a block or a statement; `;` with no words before it (empty statement);
`{` with no header; nesting deeper than **64** blocks (Claude's call: guards
the recursive parser against hostile input; ns10 nests 2 deep).

**Error messages never quote source text** (anti-goal: the TSIG secret must not
appear in output). They give the position and a fixed description only.

`include` parses as an ordinary statement. Refusing it is the importer's job
(leg 6), as the architecture already says (Claude's call: the CST stays a
faithful picture of the file).

## 4. What the CST leaves to later legs

The CST does not interpret keywords or classify statements. `if` /
`elsif` / `else` and `on commit { … }` are blocks whose header is
`if <expr tokens>` and so on. An `else` block that follows an `if` block is a separate
item, and leg 4 pairs them up. An expression inside a header or a statement
is a flat token list (with parentheses, commas and operators as tokens) until
leg 4.

## 5. Comment attachment (dhcpres §5.8)

`cst.Comments(*File) []Attached` lists every comment exactly once, with a kind and an
owner. It follows dhcpres's parser (`syntax/parser.py`) exactly, so that leg 5 can
carry dhcpres's anchoring over:

| Kind | Rule |
| --- | --- |
| `Before` | comments in an item's `Leading`. At top level, a comment followed by a blank line ends the group, and the group becomes a `CommentGroup` instead. Inside a block, blank lines do not end the group (as dhcpres) |
| `Inline` | the comment in `Tail` of a statement or `OpenTail` of a block. The comment after a block's `}` is `Inline` if `OpenTail` has none, otherwise `Trailing` (as dhcpres: no comment is lost) |
| `Trailing` | comments in a block's `Closing` (after the last statement, before `}`) |
| `Free` | comments in a `CommentGroup` or in `File.End`, owned by the file. Their order among the top-level items is their position |
| `Section` | a `Before` group on a **top-level `host` block** whose first comment consists only of `#` characters. Leg 1 owns it by that host; leg 5 re-anchors it to the subnet the host's address falls in (dhcpres §5.8: "rendered before its first reservation") |
| `Interior` | a comment between the words of a statement or header (for example inside a multi-line `option domain-search`). dhcpres refused these. dhcpd accepts them, so the CST keeps them (Dan); the model and API layers associate them with the intended block or region (§8) |

In the ns10 file this gives: `# DDNS updates section` → `Before` `ddns-updates
on`; `# allow booting;` → `Before` `allow bootp`; the two `####…` dividers with their
`WIRED` / `WIFI SECTION` lines → `Section` on the first host of each section;
the two comments inside host blocks → `Before` the option that follows them.
A golden file pins this list for the anonymised fixture.

## 6. Fixtures and the live file

- `testdata/conf/ns10-anon.conf`: the ns10 file, anonymised by
  `go run ./tools/anonymise`, which uses the new lexer, so whitespace,
  comments' shapes and layout stay byte-for-byte. It replaces host names
  (consistently everywhere a name appears: `host`, `host-name`,
  `ddns-hostname`), MACs (`02:00:00:00:xx:xx`, locally administered,
  sequential), client identifiers, `ddns-txt` values, the TSIG secret, the site
  domain (→ `example.net`), and the text of every comment that is not only `#`.
  IP addresses and the generic zone labels (`wired`, `wifi`, `mgmt`, …) stay,
  because they carry no host identity once the names are gone (Claude's call; Dan
  may want them remapped).
- A test checks the anonymisation itself. When the live file is present locally,
  no host name, MAC, client ID, `ddns-txt` value, secret or comment text from it
  appears in the fixture.
- `testdata/conf/features.conf`: hand-written. It covers what ns10 does not use: nested
  groups, shared-network, class and subclass, failover peer, `if`/`elsif`/`else`,
  `on commit|release|expiry`, expressions with every punctuation and operator
  token, colon hex, escaped and multi-line strings, every comment kind,
  several statements on one line, an empty block `{}`, `include`. It aims to be
  valid for dhcpd 4.4.3-P1, but leg 2's test container is what verifies that.
- `testdata/conf/crlf.conf`: a small file with CRLF line endings.
  `.gitattributes` marks `testdata/**` as `-text` so git never rewrites line endings.
- **The live file** (`template/live/*.conf`, gitignored) is tested by
  `TestLiveRoundTrip`, which skips when the file is absent (CI, fresh clones). On a
  mismatch it reports only the first differing byte offset and line number, never
  file content, because the raw file holds the TSIG secret.

## 7. Layout and tooling

```
go.mod                       module github.com/oraclepython/mooring, go 1.27
internal/conf/lexer/         token.go lexer.go (+ _test, fuzz)
internal/conf/cst/           cst.go print.go comments.go (+ _test)
internal/conf/parser/        parser.go (+ _test, fuzz, live_test.go)
tools/anonymise/             main.go (+ _test)
testdata/conf/               ns10-anon.conf ns10-anon.comments.golden features.conf crlf.conf
```

`staticcheck` is pinned as a Go tool dependency (`go get -tool`), so
`go tool staticcheck ./...` works without a global install (Claude's call).
Every exported identifier has a doc comment (architecture §13).

## 8. Settled with Dan (2026-11-19)

- IP addresses and generic zone labels **stay as they are** in the anonymised
  fixture (§6) (Dan).
- `Interior` comments are **kept in the CST** (§5) (Dan). Associating such a
  comment with the block or region it is meant for is the job of an upper
  layer, the model and REST API logic (legs 5–7), not the parser (Dan). Leg 5
  must give every `Interior` comment an anchor in the model rather than refuse it
  at import.

## 9. Notes for later legs (from the leg 1 review)

- Leg 5: a comment after an Allman-style header and before `{` (e.g.
  `host h # laptop` newline `{`) is `Interior` in the CST; anchoring should
  treat a comment after the last header word as the block's inline comment
  (ns10 uses Allman braces).
- Leg 5: `Section` detection matches dhcpres (`^#+$` on the group's first
  comment, so a lone `#` qualifies); leg 5 also applies dhcpres's rule that the
  divider belongs to the subnet only when on the subnet's lowest-address host.
- Leg 2: parser errors reuse `*lexer.Error`; consider a neutral package for
  `Pos`/`Error` (e.g. `internal/conf/pos`) before more packages import `lexer`
  for that type alone. Also verify with the dhcpd -t container whether dhcpd
  accepts `};` after a block (Mooring currently rejects it as an empty
  statement).
