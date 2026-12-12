#!/usr/bin/env python3
"""check-tracking.py: the three tracking indexes agree with their item files.

    scripts/check-tracking.py      print every mismatch; exit 1 if any

Checks (docs/backlog.md + docs/01.legs-backlog/, docs/legs-index.md +
docs/02.legs-index/, docs/legs-done.md + docs/03.legs-done/):

  backlog   every file has exactly one row and every row a file; the file's
            heading ID and title, `Status:` and `Area:` equal the row, its
            area table and its file name; every open or parked entry sits in
            a timeline group (or is listed as housekeeping) and its file's
            `Timeline group:` names that group; the timeline names only
            known IDs, each once
  index     every file has exactly one row and every row a file; a row
            marked ✅ has a file whose `State:` says done, and the other way
            round; every B-NNN in a file or row exists in the backlog
  done      every file has exactly one row and every row a file

Reads only docs/; standard library only.
"""
import os
import re
import sys

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'docs')
errors = []


def err(msg):
    errors.append(msg)


def read(*p):
    with open(os.path.join(ROOT, *p), encoding='utf-8') as f:
        return f.read()


def cells(line):
    return [c.strip() for c in re.split(r'(?<!\\)\|', line)[1:-1]]


def field(text, name):
    m = re.search(r'^- \*\*' + re.escape(name) + r':\*\* ?(.*)$', text, re.M)
    return m.group(1).strip() if m else None


def rows_linking(index_text, folder):
    """Rows of the index that link a file in folder: (target file, cells, line no.)."""
    out = []
    for n, line in enumerate(index_text.splitlines(), 1):
        if not line.startswith('| '):
            continue
        m = re.match(r'^\| \[[^\]]+\]\(' + re.escape(folder) + r'/([^)]+)\)', line)
        if m:
            out.append((m.group(1), cells(line), n))
    return out


def files(folder):
    return sorted(f for f in os.listdir(os.path.join(ROOT, folder)) if f.endswith('.md'))


def pair(name, index_file, folder, rows):
    """Every file has exactly one row and every row an existing file."""
    have = set(files(folder))
    seen = {}
    for target, _, n in rows:
        seen.setdefault(target, []).append(n)
        if target not in have:
            err(f'{index_file}:{n}: row links {folder}/{target}, which does not exist')
    for f in sorted(have):
        if f not in seen:
            err(f'{folder}/{f}: no row in {index_file}')
        elif len(seen[f]) > 1:
            err(f'{folder}/{f}: {len(seen[f])} rows in {index_file} (lines {seen[f]})')


# ---------- backlog ----------
B = 'backlog.md'
backlog = read(B)
brows = rows_linking(backlog, '01.legs-backlog')
pair('backlog', B, '01.legs-backlog', brows)

area_of_line = {}
area = None
for n, line in enumerate(backlog.splitlines(), 1):
    m = re.match(r'^## (.+)$', line)
    if m:
        area = m.group(1).strip()
    area_of_line[n] = area

entries = {}  # B-NNN -> (status, file)
for target, c, n in brows:
    path = os.path.join(ROOT, '01.legs-backlog', target)
    rid = re.match(r'\[(B-\d+)\]', c[0])
    rid = rid.group(1) if rid else '?'
    if not target.startswith(rid + '-'):
        err(f'{B}:{n}: row {rid} links {target} (file name must start with {rid}-)')
    if len(c) != 3:
        err(f'{B}:{n}: row {rid} has {len(c)} cells, want 3 (ID, title, status)')
        continue
    title, status = c[1], c[2]
    entries[rid] = (status, target)
    if not os.path.exists(path):
        continue
    text = read('01.legs-backlog', target)
    head = re.match(r'^# (B-\d+): (.*)$', text, re.M)
    if not head or head.group(1) != rid:
        err(f'01.legs-backlog/{target}: heading must be "# {rid}: <title>"')
    elif head.group(2).strip() != title:
        err(f'01.legs-backlog/{target}: title "{head.group(2).strip()}" differs from {B}:{n} "{title}"')
    fs = field(text, 'Status')
    if fs != status:
        err(f'01.legs-backlog/{target}: Status "{fs}" differs from {B}:{n} "{status}"')
    fa = field(text, 'Area')
    if fa != area_of_line.get(n):
        err(f'01.legs-backlog/{target}: Area "{fa}" differs from its table in {B} ("{area_of_line.get(n)}")')

# timeline
tl = re.search(r'^## Timeline\n(.*?)(?=^## )', backlog, re.M | re.S)
group_of = {}
if not tl:
    err(f'{B}: no "## Timeline" section')
else:
    for line in tl.group(1).splitlines():
        if not re.match(r'^\| (N\d+\w*|—) \|', line):
            continue
        c = cells(line)
        label = c[0] if c[0] != '—' else re.sub(r'\*', '', c[2]).split('(')[0].strip()
        for bid in re.findall(r'B-\d+', c[3]):
            if bid not in entries:
                err(f'{B} timeline: {label} names {bid}, which has no entry')
            elif bid in group_of:
                err(f'{B} timeline: {bid} is in both {group_of[bid]} and {label}')
            else:
                group_of[bid] = label
    m = re.search(r'^Housekeeping items \((.*?)\) are in the legs index', tl.group(1), re.M)
    for bid in re.findall(r'B-\d+', m.group(1) if m else ''):
        group_of.setdefault(bid, 'housekeeping (legs index)')

for bid, (status, target) in sorted(entries.items()):
    planned = status.startswith('open') or status.startswith('parked')
    grp = group_of.get(bid)
    if planned and not grp:
        err(f'{bid} ({status}): in no timeline group and not housekeeping')
    path = os.path.join(ROOT, '01.legs-backlog', target)
    if grp and os.path.exists(path):
        fg = field(read('01.legs-backlog', target), 'Timeline group')
        if fg != grp:
            err(f'01.legs-backlog/{target}: Timeline group "{fg}" differs from the timeline ("{grp}")')

known = set(entries)


def check_ids(where, text):
    for bid in sorted(set(re.findall(r'\bB-\d{3}\b', text))):
        if bid not in known:
            err(f'{where}: names {bid}, which has no backlog entry')


# ---------- legs index ----------
I = 'legs-index.md'
index = read(I)
irows = rows_linking(index, '02.legs-index')
pair('index', I, '02.legs-index', irows)
for target, c, n in irows:
    path = os.path.join(ROOT, '02.legs-index', target)
    check_ids(f'{I}:{n}', ' '.join(c))
    if not os.path.exists(path):
        continue
    text = read('02.legs-index', target)
    check_ids(f'02.legs-index/{target}', text)
    state = field(text, 'State') or ''
    row_done = '✅' in ' '.join(c)
    file_done = '✅' in state
    if row_done != file_done:
        err(f'02.legs-index/{target}: State "{state}" and {I}:{n} disagree on done (✅)')

# ---------- legs done ----------
Dn = 'legs-done.md'
done = read(Dn)
pair('done', Dn, '03.legs-done', rows_linking(done, '03.legs-done'))
for f in files('03.legs-done'):
    check_ids(f'03.legs-done/{f}', read('03.legs-done', f))

if errors:
    for e in errors:
        print(e)
    print(f'check-tracking: {len(errors)} mismatch(es)')
    sys.exit(1)
print(f'check-tracking: ok ({len(entries)} backlog, {len(irows)} index, '
      f'{len(files("03.legs-done"))} done)')
