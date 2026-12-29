#!/usr/bin/env python3
# Даёт «плюсовым» каналам, делящим tvg-id с базовым каналом, свой tvg-id (KEY_pN)
# и пишет привязки для name_aliases.txt. Исходный m3u не меняется.
# Запуск: python3 plus_fix.py playlist.m3u8 /tmp/new_tgu.xml.gz
import re, sys, gzip, collections, unicodedata
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
pl_path = sys.argv[1]; src_path = sys.argv[2]
n = datetime.now(timezone.utc).timestamp()
def norm(s):
    s = unicodedata.normalize('NFKD', s.lower())
    s = re.sub(r'\([^)]*\)|\[[^\]]*\]|\+\d+', ' ', s)
    s = re.sub(r'\b(hd|fhd|uhd|4k|orig|50|international|тв|канал)\b', ' ', s)
    return re.sub(r'[^a-z0-9а-яё]+', '', s)
def p(s, z):
    d = datetime.strptime(s, '%Y%m%d%H%M%S').replace(tzinfo=timezone.utc).timestamp()
    off = int(z[1:3]) * 3600 + int(z[3:]) * 60
    return d - off if z[0] == '+' else d + off
byname, fresh, ids = {}, set(), set()
for ev, el in ET.iterparse(gzip.open(src_path, 'rb')):
    if el.tag == 'channel':
        ids.add(el.get('id'))
        for d in el.findall('display-name'):
            if d.text: byname.setdefault(norm(d.text), el.get('id'))
    elif el.tag == 'programme':
        st = el.get('stop', '')
        if len(st) >= 20 and p(st[:14], st[15:20]) > n: fresh.add(el.get('channel'))
        el.clear()
rx = re.compile(r'tvg-id="([^"]+)" tvg-name="([^"]*)"')
lines = open(pl_path, encoding='utf-8', errors='ignore').read().split('\n')
g = collections.defaultdict(set)
for l in lines:
    m = rx.search(l)
    if m: g[m.group(1)].add(m.group(2))
base_of = {}
for k, names in g.items():
    plus = [x for x in names if re.search(r'\+[1-9]', x)]
    plain = [x for x in names if not re.search(r'\+\d', x)]
    if plus and plain:
        for pn in plain:
            b = byname.get(norm(pn))
            if b: base_of[k] = b; break
aliases, changed, skipped = {}, 0, collections.Counter()
for i, l in enumerate(lines):
    m = rx.search(l)
    if not m: continue
    k, name = m.groups()
    if k not in g or not re.search(r'\+[1-9]', name): continue
    if not any(re.search(r'\+[1-9]', x) for x in g[k]) or not any(not re.search(r'\+\d', x) for x in g[k]): continue
    N = re.search(r'\+(\d+)', name).group(1)
    b = base_of.get(k)
    cid = f'{b}-pl{N}' if b else None
    if not cid or cid not in ids or cid not in fresh:
        skipped[(k, name)] += 1; continue
    nk = f'{k}_p{N}'
    lines[i] = l.replace(f'tvg-id="{k}"', f'tvg-id="{nk}"', 1)
    aliases[nk] = (cid, name); changed += 1
out = pl_path.rsplit('.', 1)[0] + '.fixed.m3u8'
open(out, 'w', encoding='utf-8').write('\n'.join(lines))
with open('/tmp/aliases_plus.txt', 'w', encoding='utf-8') as f:
    for nk, (cid, name) in sorted(aliases.items()): f.write(f'{nk} => {cid}   # {name}\n')
print(f'изменено строк: {changed}; новых ключей: {len(aliases)}; пропущено (нет базы/данных): {sum(skipped.values())}')
print('файл:', out, '; привязки: /tmp/aliases_plus.txt')
for (k, nm), c in sorted(skipped.items())[:60]: print('  пропуск', k, nm)
