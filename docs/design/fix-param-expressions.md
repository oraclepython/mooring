# Fix: `= expression` on server parameters — design notes

Status: **planned, awaiting Dan's review**, 2026-11-21. Branch
`fix/param-expressions`. A small fix branch between leg 6a and leg 6b (Dan,
2026-11-21). The task plan is
[docs/plans/fix-param-expressions.md](../plans/fix-param-expressions.md).

## 1. The gap

dhcpd accepts `keyword = <data-expression>;` for every parameter that is a
server-universe option, for example
`ddns-hostname = concat("h-", binary-to-ascii(16, 8, "-", substring(hardware, 1, 6)));`.
The path:
- `parse_statement`'s default case looks the keyword up in the server
  universe and calls `parse_option_statement` (`common/parse.c` ~:2715);
- `parse_option_statement` takes `= ` followed by a data expression
  (`common/parse.c:4903-4918`).

Mooring's import refuses the same file with `L2-args`. Confirmed on
2026-11-21: the file above passes real `dhcpd -t` 4.4.3-P1 (exit 0) and
`model.FromFile` refuses it. Two reasons:
- the catalogue's argument grammar for parameters has no `= expression`
  form;
- `model.Param` has no field for an expression.

This breaks the corpus rule: Mooring may refuse a file dhcpd accepts only for
a cited reason. ns10 does not use the form, so nothing changes there.

**Not a gap:** a duplicate `hardware` line in a host. dhcpd refuses that file
(`dhcpd -t` exit 1) and Mooring refuses it too (`L2-repeat`), so they agree.
The leg 6a notes are corrected.

## 2. Decisions (Claude's call)

1. **Which parameters.** Exactly those that dhcpd parses through the server
   universe: the catalogue's Parameter entries whose keyword is a name in
   `server/stables.c`'s server option table, and which are not handled by a
   dedicated token case in `parse_statement`. The set is derived from the
   source and pinned by a `pexpr:` corpus family against real `dhcpd -t`
   (accept for each listed parameter, reject for a dedicated-token keyword
   such as `hardware = …`).
2. **Model.** `Param` gains `Expr expr.Node`. Exactly one of `Args` and
   `Expr` is set, as for `Option`. Model JSON adds an optional `expr`
   field. `model_version` is unchanged: stored revisions without it decode
   as before, and nothing older can contain one.
3. **Round trip.** Import builds `Expr` from the CST. Render prints it with
   `expr.Format`. `equiv` compares it with `expr.Equal`. SelfCheck covers
   all of this.
4. **Semantics.** A parameter set by an expression has a value that dhcpd
   computes at run time:
   - `Effective` reports it as conditional, with the expression's text as
     the value;
   - checks that read a parameter's value (C6's `ddns-update-style` and
     `update-static-leases`, `authoritative` placement, global-only, and the
     rest) treat it as unknown. They never raise an Error from a value they
     cannot know. They raise one Warning, `S-computed-param`, naming the
     check that could not decide (Dan's principle: report what Mooring
     cannot check, never stay silent).
5. **API.** It follows automatically: L2 parses the statement text with the
   same catalogue, so `POST /v1/global/statements {"statement": "ddns-hostname = concat(…)"}`
   works.
