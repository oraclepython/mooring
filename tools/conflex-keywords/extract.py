# Extracts the keyword set of conflex.c intern() by symbolic walk of its
# if/switch structure. usage: python3 -I kw.py intern.inc
import re,sys
src=open(sys.argv[1]).read()
src=re.sub(r'/\*.*?\*/','',src,flags=re.S)
src=re.sub(r'("ick-first-value"\)) \|\|\s*(!strcasecmp \(atom \+ 1, "ick"\))',r'\1) return PICK; if (\2',src)  # the only || in intern()
toks=re.findall(r"'(?:\\.|[^'])'|\"(?:\\.|[^\"])*\"|[A-Za-z_]\w*|\d+|==|!=|&&|\|\||[^\s\w]",src)
i=0
out=set(); unk=set()
def peek(): return toks[i] if i<len(toks) else None
def nxt():
    global i; t=toks[i]; i+=1; return t
def skip_balanced(o,c):
    global i
    d=0
    while True:
        t=nxt()
        if t==o: d+=1
        elif t==c:
            d-=1
            if d==0: return
def parse_cond():
    # at '(' ; returns list of constraint fns or None
    global i
    s=i; skip_balanced('(',')'); e=i
    inner=toks[s+1:e-1]
    parts=[];cur=[];d=0
    for t in inner:
        if t=='(':d+=1
        if t==')':d-=1
        if t=='&&' and d==0: parts.append(cur);cur=[]
        else: cur.append(t)
    parts.append(cur)
    cons=[]
    for p in parts:
        j=' '.join(p)
        while j.startswith('( ') and j.endswith(' )'): j=j[2:-2]
        m=re.fullmatch(r"atom \[ (\d+) \] == '(.)'",j)
        if m: cons.append(('ch',int(m[1]),m[2]));continue
        m=re.fullmatch(r'! strcasecmp \( atom \+ (\d+) , "(.*)" \)',j)
        if m: cons.append(('exact',int(m[1]),m[2]));continue
        m=re.fullmatch(r'! strncasecmp \( atom \+ (\d+) , "(.*)" , (\d+) \)',j)
        if m: cons.append(('pre',int(m[1]),m[2][:int(m[3])]));continue
        m=re.fullmatch(r"tolower \( \( unsigned char \) atom \[ (\d+) \] \) == '(.)'",j)
        if m: cons.append(('ch',int(m[1]),m[2]));continue
        m=re.fullmatch(r"(?:atom \[ (\d+) \] == (?:0|'\\0')|! atom \[ (\d+) \])",j)
        if m: cons.append(('end',int(m[1] or m[2])));continue
        m=re.fullmatch(r"isascii \( atom \[ (\d+) \] \)",j)
        if m: continue
        unk.add(j); cons.append(('unk',))
    return cons
def apply(env,cons):
    env=dict(env); 
    for c in cons:
        if c[0]=='exact':
            for k,ch in enumerate(c[2].lower()): env[c[1]+k]=ch
            env['end']=c[1]+len(c[2])
        elif c[0]=='pre':
            for k,ch in enumerate(c[2].lower()): env[c[1]+k]=ch
        elif c[0]=='ch': env[c[1]]=c[2].lower()
        elif c[0]=='end': env['end']=c[1]
    return env
def emit(env):
    e=env.get('end')
    if e is None: unk.add('noend '+str(env)); return
    w=''.join(env.get(k,'?') for k in range(e))
    out.add(w)
def stmt(env):
    global i
    t=peek()
    if t=='{':
        nxt()
        while peek()!='}': stmt(env)
        nxt(); return
    if t=='if':
        nxt(); cons=parse_cond(); stmt(apply(env,cons))
        if peek()=='else':
            nxt(); stmt(env)
        return
    if t=='switch':
        nxt(); skip_balanced('(',')'); stmt(env); return
    if t=='case':
        nxt()
        j=i
        while toks[i]!=':': i+=1
        m=toks[j:i]; i+=1
        if len(m)==1 and m[0].startswith("'"):
            env=dict(env); env[0]=m[0][1].lower(); 
            # case env applies to following stmts until next case: handled by caller loop
            return ('case',env)
        return ('case',env)
    if t=='return':
        nxt(); r=nxt()
        if r not in ('dfv',): emit(env)
        while nxt()!=';':pass
        return
    # other statement
    while nxt()!=';': pass
# top-level: skip to switch
while toks[i]!='switch': i+=1
nxt(); skip_balanced('(',')'); assert nxt()=='{'
env={}
cenv={}
while peek()!='}':
    if peek()=='case' or peek()=='default':
        t=nxt()
        j=i
        while toks[i]!=':': i+=1
        m=toks[j:i]; i+=1
        cenv={0:m[0][1].lower()} if t=='case' and m and m[0].startswith("'") else {}
        continue
    if peek()=='break': 
        while nxt()!=';':pass
        continue
    stmt(cenv)
for w in sorted(out): print(w)
print('UNK',sorted(unk),file=sys.stderr)
