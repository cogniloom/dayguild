"""Assemble the Docusaurus tree from our procedures, command references and app presets."""
import json
import os
from pathlib import Path
import re
import shutil
import sys

SITE = Path(__file__).resolve().parent
ROOT = SITE.parents[1]
OUT = SITE / 'generated'
MANUAL = SITE.parent / 'manual'
STAGE = os.environ.get('DAYGUILD_DOCS_STAGE') == '1'
PUBLIC = 'https://dayguild.dev.teraniq.com' if STAGE else 'https://dayguild.com'
APP = 'https://app.dev.teraniq.com' if STAGE else 'https://app.dayguild.com'
sys.path.insert(0, str(ROOT / 'comparisons'))
from manuals import PROFILES, sample

if OUT.exists():
    shutil.rmtree(OUT)
docs, static = OUT / 'docs', OUT / 'static'
docs.mkdir(parents=True)
static.mkdir()
shutil.copytree(MANUAL / 'figures', docs / 'figures')
# Small SVGs otherwise become inline data URLs, blocked by the site's image policy.
for diagram in (MANUAL / 'figures').glob('*.svg'):
    shutil.copyfile(diagram, static / diagram.name)
shutil.copytree(MANUAL / 'examples', static / 'examples')
shutil.copyfile(ROOT / 'marketing/favicon.svg', static / 'sun.svg')
shutil.copyfile(ROOT / 'marketing/assets/strata-font.woff2', static / 'inter.woff2')
nav = json.loads((SITE / 'navigation.json').read_text())
pages = {path.stem: path.read_text().strip() for path in (SITE / 'pages').glob('*.mdx')}

# Each section is addressed by its original heading. Renaming a source heading
# without updating a reference fails the build instead of dropping a procedure.
sections = {}
for path in sorted(MANUAL.glob('*.md')):
    for part in re.split(r'^## ', path.read_text(), flags=re.M)[1:]:
        title, text = part.split('\n', 1)
        if title in sections:
            raise ValueError(title)
        text = re.sub(r'^\*(Figure|Diagram) \d+\. ', '*', text.strip(), flags=re.M)
        sections[title] = text.replace('](figures/', '](./figures/')


def reference(slug, title, *headings):
    pages[slug] = '# ' + title + '\n\n' + '\n\n'.join(
        '## ' + heading + '\n\n' + sections[heading] for heading in headings)


def extend(slug, *headings):
    for heading in headings:
        pages[slug] += '\n\n## ' + heading + '\n\n' + sections[heading]


reference('file-locations', 'Files and profiles', 'File locations and ownership')
reference('environment', 'Connect environment variables', 'Runner environment reference')
reference('conversations', 'Thread and goal controls', 'Manage a conversation')
reference('studio-commands', 'Studio commands', 'Studio command reference')
reference('data', 'Import and export tasks', 'Rehearse a task import',
          'Import contract and recovery', 'Export and verify a filtered view')
reference('verify-restore', 'Restore verification', 'Validate a recovered project')
reference('services', 'Accounts and integrations', 'Identity and optional services')
reference('architecture', 'System architecture', 'System boundaries')
reference('jobs', 'How assignments reach Codex', 'Assignment delivery and leases', 'Job state transitions')
reference('http', 'HTTP endpoints', 'Browser and worker HTTP contracts')
reference('receipts', 'Recover a write after a lost response', 'Tracked writes and receipts')
reference('mcp', 'MCP reference', 'Model Context Protocol')
reference('limits', 'Service limits', 'Resource limits and health checks')
reference('recovery', 'Recover a local server', 'Local service recovery')

extend('install', 'Select a deployment')
extend('connect', 'Check the runner before assigning')
extend('review', 'Answer a running request')
extend('studio', 'Inspect capabilities and use Studio')
extend('hosted-guild', 'Configure the Guild gateway')
extend('install-errors', 'Installation and startup failures')
extend('assignment-errors', 'Connection and job failures')

# Replace summaries with executable procedures while keeping inbound fragments.
pages['backup'] = (pages['backup'].split('## Take a consistent copy')[0] +
    '## Back up the local volume {#take-a-consistent-copy}\n\n' + sections['Back up the local volume'] +
    '\n\n## Restore onto an empty volume {#rehearse-recovery}\n\n' + sections['Restore onto an empty volume'] +
    '\n\n[Validate the recovered project](/docs/verify-restore/).')
def subsection(title, start):
    return sections[title].split('### ' + start + '\n', 1)[1].strip()


pages['update'] += '\n\n## What changes\n\n' + subsection(
    'Upgrade, move or roll back', 'What changes').replace('### Rollback', '## Rollback')
pages['commands'] += '\n\n## Invocation and behavior\n\n' + subsection('Command reference', 'Invocation')
pages['agents'] += '\n\n## Test one assignment\n\n' + subsection(
    'Configure a role and test handoff', 'Test one assignment')
pages['models'] += '\n\n## Background work and closing tasks\n\n' + sections[
    'Configure model defaults'].split('\n\n', 3)[3]
pages['data'] = pages['data'].replace('the packaged `examples/jira.csv` file', '<a download href="/docs/examples/jira.csv">the duplicate test file</a>')
pages['data'] += '\n\n[See field mappings and examples for each product](/docs/migrate/).'
pages['project-files'] += ('\n\n## Sample project files\n\nDownload <a download href="/docs/examples/brief.md">brief.md</a> and '
    '<a download href="/docs/examples/scope.txt">scope.txt</a> into an empty test directory. Inspect both before granting access.')
pages['configure'] += ('\n\n## Service configuration\n\nCheck [program and profile locations](/docs/file-locations/), '
    '[environment variables](/docs/environment/) and the [command reference](/docs/commands/).')

for slug, anchor, figure in [
    ('start', 'plan-with-dawn', 'workspace'), ('pair', '1-approve-your-computer', 'pair'),
    ('pair', '2-authorize-your-codex-account', 'device'), ('models', 'start-with-an-available-model', 'defaults'),
    ('agents', 'give-each-role-one-job', 'profile'), ('memory', 'connect-your-account', 'memory'),
    ('notifications', 'keep-track-of-replies', 'delivery'), ('local-board', 'start-the-board', 'local-login')
]:
    marker = '{#' + anchor + '}'
    picture = re.search(r'^!\[.*?\]\(.*?figure-' + figure + r'\.png\)\n\n\*.*?\*$',
                        '\n'.join(sections.values()), re.M)[0]
    before, sep, after = pages[slug].partition(marker)
    if not sep:
        raise ValueError(anchor)
    paragraph, rest = after.strip().split('\n\n', 1)
    pages[slug] = before + sep + '\n\n' + paragraph + '\n\n' + picture + '\n\n' + rest


def migration(p):
    name, slug = p['name'], p['id']
    kind = p['format'].upper()
    accepted = 'JSON or CSV' if slug == 'trello' else kind
    target = static / 'migrate' / slug
    target.mkdir(parents=True)
    file = sample(target, p)
    fields = ['Title', 'Description', 'Status', 'Priority', 'Due date', 'Start date', 'Item type', 'Tags']
    mapping = 'Use one Markdown checkbox per line. Review the checked and unchecked lines before saving.'
    if kind != 'MD':
        rows = [f'| `{col}` | {field} |' for col, field in zip(p['columns'], fields, strict=True)]
        mapping = f'| {name} | Dayguild |\n| --- | --- |\n' + '\n'.join(rows)
    key_name = re.sub('[^a-z0-9]+', '-', name.lower()).strip('-')
    return f"""# Migrate from {name}

Import {accepted} files and export a {kind} file with the {name} preset. Try the sample in a spare project first.

<a download href="/docs/migrate/{slug}/{file}">Download {kind} example</a> · [Open Dayguild](@APP@/)

## 1. Get your {name} tasks {{#1-get-your-{key_name}-tasks}}

{p['step']}

[{name} reference]({p['source']})

## 2. Match your columns

Open the destination project, choose **Import** and select **{name}**. Choose your {accepted} file. The original stays in your browser. The preview checks for duplicates among the tasks you can see.

:::note
{p['check']}
:::

{mapping}

## 3. Check and import

Review the status choices, dates and skipped rows. Expand the preview entries to check details. Only mapped fields are sent when you confirm. Imports create new unassigned tasks. Review the results in **All work** before assigning people or agents.

See [file limits and recovery](/docs/migrate/#limits) before importing a large list.

## Export from Dayguild for {name} {{#export}}

Filter a view to the items you want to take with you. Choose **Export → Export for another product → {name} → Download file** to save a {kind} file.

{p['out']}"""


products = []
for p in sorted(PROFILES, key=lambda x: x['name'].lower()):
    key = 'migrate-' + p['id']
    nav['Migration guides'][key] = p['name']
    pages[key] = migration(p)
    products.append(f"| [{p['name']}](/docs/migrate/{p['id']}/) | {p['format'].upper()} |")
pages['migrate'] = pages['migrate'].replace('@PRODUCTS@', '\n'.join(products))

tokens = {
    '@SITE@': PUBLIC.split('//')[1], '@APP@': APP,
    '@CLI@': 'dayguild-preview' if STAGE else 'dayguild',
    '@STATE@': 'dayguild' if STAGE else 'dayguild.com',
    '@WINAPP@': 'Dayguild Connect Preview' if STAGE else 'Dayguild Connect',
    '@WINSTATE@': 'Dayguild Preview' if STAGE else 'Dayguild.com',
}
if STAGE:
    for name in pages:
        text = pages[name].replace('https://app.dayguild.com', APP).replace('https://dayguild.com', PUBLIC)
        text = text.replace('.local/share/dayguild.com/', '.local/share/dayguild/').replace('\\Dayguild.com', '\\Dayguild Preview')
        text = text.replace('\\Programs\\Dayguild Connect', '\\Programs\\Dayguild Connect Preview')
        text = text.replace('/dayguild-connect/release-', '/dayguild-preview-connect/release-')
        pages[name] = re.sub(r'(?<![./\w-])dayguild(?= (?:resume|connect|pair|studio|autostart)\b)', 'dayguild-preview', text)

sidebar = []
for group, items in nav.items():
    sidebar.append(dict(type='category', label=group, items=list(items), collapsed=group not in ('Getting started', 'Dayguild Connect')))
    for name, label in items.items():
        slug = '/' if name == 'quickstart' else '/' + name.replace('migrate-', 'migrate/') + '/'
        text = pages.pop(name)
        for key, value in tokens.items():
            text = text.replace(key, value)
        text = text.replace('](/downloads/', '](' + PUBLIC + '/downloads/')
        for page in ('privacy', 'imprint', 'terms'):
            text = text.replace('](/' + page + '/', '](' + PUBLIC + '/' + page + '/')
        text = re.sub(r'!\[(.*?)\]\(\./figures/([a-z]+\.svg)\)',
                      r'<Figure alt="\1" src="/docs/\2" />', text)
        if "<Figure " in text:
            text = "import Figure from '@theme/MDXComponents/Img';\n\n" + text
        meta = f'---\nslug: {slug}\nsidebar_label: {json.dumps(label)}\n---\n\n'
        (docs / (name + '.mdx')).write_text(meta + text + '\n')
if pages:
    raise ValueError(f'Pages missing in navigation: {list(pages)}')
(OUT / 'sidebar.json').write_text(json.dumps({'manual': sidebar}, ensure_ascii=False, indent=2))
