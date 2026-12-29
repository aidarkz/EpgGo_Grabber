#!/usr/bin/env python3
# Поиск свежего EPG для каналов без программы по всем скачанным источникам. Ничего не меняет.
import gzip, re, os, glob, sys, unicodedata, difflib
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
D = sys.argv[1] if len(sys.argv) > 1 else './epg_sources'
if not os.path.isdir(D):
    raise SystemExit(f'нет папки {D}: сначала ./epg_download_bin')
n = datetime.now(timezone.utc).timestamp()
def norm(s):
    s = unicodedata.normalize('NFKD', s.replace('&amp;', '&').lower())
    s = re.sub(r'\([^)]*\)|\[[^\]]*\]', ' ', s)
    s = re.sub(r'\b(hd|fhd|uhd|4k|orig|50|ua|kz|by|tv|тв|канал)\b', ' ', s)
    return re.sub(r'[^a-z0-9а-яё+]+', '', s)
def p(s, z):
    d = datetime.strptime(s, '%Y%m%d%H%M%S').replace(tzinfo=timezone.utc).timestamp()
    off = int(z[1:3]) * 3600 + int(z[3:]) * 60
    return d - off if z[0] == '+' else d + off
want = {
 '7989': 'Россия 1 +7 (Владивосток)', '2572': 'Седьмой канал', '2278': 'Шансон ТВ', '2051': 'МАТЧ! +0 (Белгород)',
 '93253': 'СПАС +7 (Владивосток)', '2768': 'Арсенал HD', '2550': '8 Канал HD', '4629': 'Мир Баскетбола',
 '7506': 'Танцуй!', '9011': 'Сочный Music', '6037': 'Московское образование HD', '7702': 'Кузбасс Первый HD (Кемерево)',
 '11465': '360 (Иркутск)', '88053': '11 канал. Экспресс (Пенза)', '9166': 'Ассамблея ТВ KZ', '9157': 'БТК HD (Белорецк)',
 '2087': 'Надiя ТВ UA', '2146': 'Чернiвецький Промiнь UA', '9160': 'Сфера ТВ HD UA', '6787': 'ТРК555 HD (Алушта)',
 '8859': 'Перший Міський (Кривий Ріг) HD UA', '8860': 'Перший Міський (Одеса) FHD UA'}
wn = {k: norm(v) for k, v in want.items()}
found = {k: [] for k in want}
files = sorted(glob.glob(D + '/*'))
for i, f in enumerate(files, 1):
    print(f'[{i}/{len(files)}] {os.path.basename(f)}', file=sys.stderr)
    try:
        opener = gzip.open if f.endswith('.gz') else open
        chans, fresh = {}, set()
        for ev, el in ET.iterparse(opener(f, 'rb')):
            if el.tag == 'channel':
                for d in el.findall('display-name'):
                    if d.text: chans.setdefault(norm(d.text), (el.get('id'), d.text))
            elif el.tag == 'programme':
                st = el.get('stop', '')
                if len(st) >= 20 and p(st[:14], st[15:20]) > n: fresh.add(el.get('channel'))
                el.clear()
    except Exception as e:
        print('пропуск', os.path.basename(f), e, file=sys.stderr); continue
    keys = list(chans)
    for k, w in wn.items():
        c = chans.get(w)
        if not c:
            cm = difflib.get_close_matches(w, keys, 1, 0.92)
            c = chans[cm[0]] if cm else None
        if c and c[0] in fresh:
            found[k].append((os.path.basename(f), c[0], c[1]))
out = []
for k in want:
    if found[k]:
        for fn, cid, nm in found[k][:3]:
            out.append(f'{k} => {cid}   # {want[k]} -> {nm}  [{fn}]')
    else:
        out.append(f'# {k}  {want[k]}  (нигде нет)')
open('/tmp/ru_aliases.txt', 'w', encoding='utf-8').write('\n'.join(out) + '\n')
print(*out, sep='\n')
