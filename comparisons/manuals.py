"""One source of truth for switch guides, starter files and app field presets."""
import csv
import json
from html import unescape
from html import escape as h
from pathlib import Path
import re

HERE = Path(__file__).resolve().parent
PROFILES = json.loads((HERE / 'transfers.json').read_text())

def formats():
    keys = ('id', 'name', 'format', 'columns')
    data = [{k: p[k] for k in keys} for p in PROFILES]
    dest = HERE.parent / 'web/src/product-formats.ts'
    dest.write_text('// Generated from comparisons/transfers.json by comparisons/build.py.\n'
                    'export const products = [\n' +
                    ''.join('    '+json.dumps(p, ensure_ascii=False)+',\n' for p in data) +
                    '] as const;\n')

def sample(dest, p):
    values = ['Review the rollout plan','Confirm the first group of shoppers','In progress',
              'High','2027-03-22','2027-03-17','task','launch']
    kind = p['format']
    f = dest / (p['id']+'-example.'+kind)
    if kind == 'md':
        f.write_text('- [ ] Review the rollout plan\n- [x] Confirm the pilot group\n')
    elif kind == 'json':
        values[-1] = ['launch']
        f.write_text(json.dumps([dict(zip(p['columns'],values))],indent=2)+'\n')
    else:
        with f.open('w',newline='') as stream:
            csv.writer(stream,delimiter='\t' if kind=='tsv' else ',').writerows([p['columns'],values])
    return f.name

if __name__ == '__main__':
    formats()

def notices(render):
    """The website owns legal notices. Documentation is published by docs/site."""
    from legal import PRIVACY, TERMS, IMPRINT

    def contents(body):
        headings = []
        def anchor(match):
            existing, text = match.groups()
            label = unescape(re.sub('<[^>]*>', '', text))
            fragment = existing or re.sub('[^a-z0-9]+', '-', label.lower()).strip('-')
            if not fragment or fragment in headings:
                raise ValueError('Invalid heading in ' + label)
            headings.append(fragment)
            return f'<h2 id="{fragment}">{text}</h2>'
        pattern = r'<h2(?: id="([a-z0-9-]+)")?>(.*?)</h2>'
        body = re.sub(pattern, anchor, body)
        entries = re.findall(pattern, body)
        if len(entries) < 3:
            return body
        items = ''.join(f'<li><a href="#{key}">{text}</a></li>' for key, text in entries)
        return f'<details class="contents"><summary>On this page</summary><ul>{items}</ul></details>' + body

    urls = []
    navigation = [('Privacy policy','/privacy/'), ('Terms of service','/terms/'),
                  ('Imprint','/imprint/'), ('Documentation','/docs/')]
    for url, title, summary, text in [
        ('/privacy/', 'Privacy policy', 'How Dayguild handles account, project and agent data, and how to exercise your rights.', PRIVACY),
        ('/terms/', 'Terms of service', 'The rules for using Dayguild’s hosted public beta, working with agents and managing your account.', TERMS),
        ('/imprint/', 'Imprint', 'Who operates Dayguild, how to reach us and where to find our company registration.', IMPRINT),
    ]:
        urls.append(url)
        hero = (f'<div class="doc-head"><div class="trail"><a href="/">Dayguild</a></div>'
                f'<h1>{h(title)}</h1><p>{h(summary)}</p></div>')
        aside = ''.join(f'<a href="{link}"'+(' aria-current="page"' if link==url else '')+f'>{h(label)}</a>' for label,link in navigation)
        body = (f'<div class="doc-layout"><aside aria-label="Dayguild"><strong>Dayguild</strong>{aside}</aside>'
                f'<article>{contents(text)}</article></div>')
        render(url, title+' · Dayguild', summary, hero, body, manual=[('Dayguild','/'), (title,url)])
    return urls
