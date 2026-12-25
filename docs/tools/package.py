"""Package only the explicit documentation tree. Keep credentials and workspaces out."""
import hashlib
import re
from pathlib import Path
import sys
import zipfile

root = Path(sys.argv[1])
edition = sys.argv[2]
source = Path(sys.argv[3])
baseline = sys.argv[4]
# Ancillary implementation references are web links in the standalone kit.
repository = f'https://github.com/cogniloom/dayguild/blob/{baseline}/'
for name in ('hosting.md', 'releases.md', 'CONTRACT.md'):
    note = source / name
    body = note.read_text()
    body = body.replace('](../', '](' + repository).replace('](web/src/', '](' + repository + 'web/src/')
    body = body.replace('](docs/manual/', '](manual/')
    note.write_text(body)

for page in source.rglob('*.md'):
    for path in re.findall(r'\]\(([^)]+)\)', page.read_text()):
        if path.startswith(('https://', 'http://', 'mailto:')):
            continue
        rel, _, anchor = path.partition('#')
        target = (page.parent / rel).resolve() if rel else page
        if not target.is_file() or not target.is_relative_to(source.resolve()):
            raise ValueError(f'Bad reference in {page.name} to {path}')
        if anchor:
            headings = re.findall(r'^#+ (.+)$', target.read_text(), re.M)
            if anchor not in {re.sub(r'[^\w -]', '', h.lower()).replace(' ', '-') for h in headings}:
                raise ValueError(f'Missing section in {page.name} for {path}')

files = [root / f'Dayguild-{name}-{edition}.pdf'
         for name in ('Technical-Manual', 'Data-Transfer-Reference')]
archive = root / f'Dayguild-Documentation-{edition}.zip'
sources = [path for path in sorted(source.rglob('*')) if path.is_file()]
if len(list((source / 'samples').iterdir())) != 23:
    raise ValueError('Expected exactly 23 transfer samples')
with zipfile.ZipFile(archive, 'w', compression=zipfile.ZIP_DEFLATED) as out:
    for path in [*files, *sources]:
        if path.is_symlink() or path.suffix not in ('', '.md', '.txt', '.svg', '.png', '.pdf', '.csv', '.json', '.tsv', '.1'):
            raise ValueError(f'Unexpected file {path}')
        out.write(path, path.name if path in files else path.relative_to(source.parent))
with zipfile.ZipFile(archive) as check:
    if check.testzip() is not None:
        raise ValueError('Invalid documentation archive')
(root / 'SHA256SUMS').write_text(''.join(
    f'{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n'
    for path in [*files, archive]
))
