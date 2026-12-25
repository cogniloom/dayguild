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

def generate(public, app, render, logos):
    from guides import GUIDES
    from handbook import ARTICLES, SECTIONS
    from legal import PRIVACY, TERMS, IMPRINT

    directory = {slug: (title, lead, body) for slug, title, lead, body in GUIDES + ARTICLES}
    slugs = [slug for _, _, group in SECTIONS for slug in group]
    if sorted(slugs) != sorted(directory) or len(slugs) != len(GUIDES + ARTICLES):
        raise ValueError('Each article must appear in exactly one handbook section')
    preview = 'dev.teraniq.com' in app
    replacements = {
        '@APP@': app,
        '@SITE@': 'dayguild.dev.teraniq.com' if preview else 'dayguild.com',
        '@CLI@': 'dayguild-preview' if preview else 'dayguild',
        '@WINAPP@': 'Dayguild Connect Preview' if preview else 'Dayguild Connect',
        '@WINSTATE@': 'Dayguild Preview' if preview else 'Dayguild.com',
        '@STATE@': 'dayguild' if preview else 'dayguild.com',
    }

    def expand(body):
        for token, value in replacements.items():
            body = body.replace(token, value)
        return body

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

    formats()
    urls = []
    def page(url,title,summary,body,section=''):
        urls.append(url)
        path=[('Dayguild','/')]
        if url.startswith('/docs/') and url!='/docs/':
            path.append(('Docs','/docs/'))
        if section=='product':
            path.append(('Migration guides','/docs/migrate/'))
        path.append((title,url))
        trail = ' <span> / </span> '.join(f'<a href="{link}">{h(text)}</a>' for text,link in path[:-1])
        hero = f'<div class="doc-head"><div class="trail">{trail}</div><h1>{h(title)}</h1><p>{h(summary)}</p></div>'
        if section in ('article','product','legal'):
            if section == 'legal':
                label = 'Dayguild'
                links = [('Privacy policy','/privacy/'), ('Terms of service','/terms/'), ('Imprint','/imprint/'), ('Documentation','/docs/')]
            elif section == 'product':
                label = 'Moving your work'
                links = [('All migration guides','/docs/migrate/'), ('Import limits','/docs/migrate/#limits'),
                         ('Export instructions','#export'), ('Troubleshooting','/docs/troubleshooting/'), ('All docs','/docs/')]
            else:
                _, label, siblings = next(group for group in SECTIONS if url.split('/')[2] in group[2])
                links = [(directory[key][0], '/docs/'+key+'/') for key in siblings]
                links.append(('All docs','/docs/'))
            aside = ''.join(f'<a href="{link}"'+(' aria-current="page"' if link==url else '')+f'>{h(text)}</a>' for text,link in links)
            body = (f'<div class="doc-layout"><aside aria-label="{h(label)}"><strong>{h(label)}</strong>{aside}</aside>'
                    f'<article>{contents(body)}</article></div>')
        render(url,title+' · Dayguild',summary,hero,expand(body),manual=path)

    def filter_box(label):
        return f'<label class="doc-find"><span>{label}</span><input type="search" data-find placeholder="Search by topic or product" autocomplete="off"></label><p data-count role="status"></p>'

    products=''
    for p in PROFILES:
        slug,name=p['id'],h(p['name'])
        url='/docs/migrate/'+slug+'/'
        logo=logos.get(slug, '<span class="initial" aria-hidden="true">'+name[0]+'</span>')
        kind=p['format'].upper()
        accept='JSON or CSV' if slug=='trello' else kind
        products+=f'<a data-topic href="{url}">{logo}<strong>{name}</strong><small>{accept} ↗</small></a>'
        dest=public/url.strip('/')
        dest.mkdir(parents=True,exist_ok=True)
        example=sample(dest,p)
        steps=re.sub(r'`([^`]+)`',r'<code>\1</code>',h(p['step']))
        note='<p>Use a plain Markdown checklist. Review the checked and unchecked lines before saving.</p>' if kind=='MD' else (
            '<p>Match these source columns to your Dayguild fields. You can rename columns or skip optional fields in the preview.</p>'
            '<div class="mapping"><table><thead><tr><th>'+name+'</th><th>Dayguild</th></tr></thead><tbody>'+
            ''.join(f'<tr><td>{h(src)}</td><td>{dst}</td></tr>' for src,dst in zip(p['columns'],['Title','Description','Status','Priority','Due date','Start date','Item type','Tags']))+'</tbody></table></div>')
        related=f'<p><a href="/compare/dayguild-vs-{slug}/">Compare Dayguild and {name} →</a></p>' if slug in logos else ''
        body=f"""
<div class="doc-actions"><a class="button" href="@APP@/">Open Dayguild ↗</a><a href="{url}{example}" download>Download {kind} example</a></div>
<h2>1. Get your {name} tasks</h2>
<p>{steps}</p>
<p><a href="{h(p['source'])}">{name} reference ↗</a></p>
<h2>2. Match your columns</h2>
<p>Open the destination project, choose <strong>Import</strong> in the toolbar and select <strong>{name}</strong>. Choose your {accept} file. The original stays in your browser. The preview checks for duplicates among the tasks you can see.</p>
<blockquote>{h(p['check'])}</blockquote>
{note}
<h2>3. Check and import</h2>
<p>Review the status choices, dates and skipped rows. Expand the preview entries to check details. Only the mapped fields are sent when you confirm. Imports create new unassigned tasks. Review the results in All work before assigning people or agents.</p>
<p>Test the example in a spare project first. See <a href="/docs/migrate/#limits">file limits and recovery</a> before importing a large list.</p>
<h2 id="export">Export from Dayguild for {name}</h2>
<p>Filter a view to the items you want to take with you. Choose <strong>Export → Export for another product → {name} → Download file</strong> to save a {kind} file.</p>
<p>{h(p['out'])}</p>{related}
"""
        page(url,'Move from '+p['name']+' to Dayguild',f"Import {p['name']} tasks with {accept}, review workflow mapping and take your work back out with a {kind} export.",body,'product')

    groups = []
    for key, label, entries in SECTIONS:
        cards = []
        for i, slug in enumerate(entries, 1):
            title, summary, body = directory[slug]
            url = '/docs/'+slug+'/'
            words = unescape(re.sub(r'<[^>]+>', ' ', body)).lower()
            terms = ' '.join(sorted(set(re.findall(r'[\w.-]+', re.sub(r'@[a-z]+@', '', words)))))
            cards.append(f'<a data-topic data-words="{h(terms)}" href="{url}"><span>{i:02}</span>'
                         f'<div><h3>{h(title)}</h3><p>{h(summary)}</p></div><b aria-hidden="true">→</b></a>')
            page(url, title, summary, body, 'article')
        groups.append(f'<section data-group id="{key}"><h2>{h(label)}</h2><div class="guide-list">{"".join(cards)}</div></section>')
    links = f'<div class="product-list">{products}</div>'
    shortcuts = [('Install Connect','install'), ('Configure','configure'), ('Uninstall','uninstall'),
                 ('Troubleshoot','troubleshooting'), ('Migrate','migrate'), ('Self-host','local-board')]
    jumps = ''.join(f'<a href="/docs/{key}/">{label} →</a>' for label,key in shortcuts)
    page('/docs/','Dayguild docs','Set up your first project, install Dayguild Connect and put Dawn to work. Find answers by topic, error message or product.',f"""
{filter_box("Find a guide")}
<div class="quick-docs" data-shortcuts>{jumps}</div>
{"".join(groups)}
<section data-group id="migration"><div class="doc-line"><h2>Migration guides</h2><a href="/docs/migrate/">All instructions →</a></div>{links}</section>""")
    page('/docs/migrate/','Move your work to Dayguild','Pick your current tool for export instructions, field mappings and a sample file. Each guide also covers exporting from Dayguild.',f"""
{filter_box("Find your product")}<section data-group>{links}</section>
<article id="limits"><h2>Before importing</h2>
<p>Choose a project where you can create work. Use a UTF-8 file of up to 5 MiB, 2,000 rows and 150 columns. In Excel or Sheets, copy the column headings and rows, then choose <strong>Or paste rows from a spreadsheet</strong> in Import. You can also save a worksheet as CSV. Extract archives first. Use one header row or enable No header row. Choose comma, tab or semicolon under File settings. Use YYYY-MM-DD or select a date order. Times are not kept.</p>
<p>Make a trial import with a few rows. Titles are required. Unmatched types default to the project’s task type or first available type. Unknown priorities become normal. Review every source status, particularly canceled or custom states. Set the destination for each before importing.</p>
<h2>Duplicates and recovery</h2>
<p>By default Dayguild skips matching titles and due dates within the file and among visible active tasks in the project. Matching ignores capitalization. A skipped row never updates an existing item. Two tasks with identical titles and dates may represent different work. Review these rows or turn off skipping.</p>
<p>A batch saves up to 50 tasks together. A failure stops subsequent batches. Check the last confirmed count and operation history, then preview again. Project rules and permissions still apply. An automatic assignment rule can block an import.</p>
<h2>What moves</h2>
<p>Flat task records can include titles, descriptions, status, priority, dates, item type and tags. Assignees, attachments, comments, custom fields, hierarchy, histories, links between tasks, and access settings do not migrate. Keep the original until you verify the results.</p>
<h2>Leaving Dayguild</h2>
<p>Open Export on a view. Choose the CSV of visible columns, JSON records or a product-specific file. The last option includes supported task fields even if a column is hidden in the view. Field permissions still apply. Files are downloaded locally. Import them into the other service yourself where supported. Some products require a spreadsheet or script. There is no live synchronization.</p></article>""")
    page('/privacy/','Privacy policy','How Dayguild handles account, project and agent data, and how to exercise your rights.',PRIVACY,'legal')
    page('/terms/','Terms of service','The rules for using Dayguild’s hosted public beta, working with agents and managing your account.',TERMS,'legal')
    page('/imprint/','Imprint','Who operates Dayguild, how to reach us and where to find our company registration.',IMPRINT,'legal')
    return urls
