"""Write the offline product reference from the same mappings as the app."""
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'comparisons'))
from manuals import PROFILES, sample

output = Path(sys.argv[1])
samples = output / 'samples'
samples.mkdir(parents=True, exist_ok=True)
fields = ['Title', 'Description', 'Status', 'Priority', 'Due date', 'Start date', 'Item type', 'Tags']
pages = []
for p in PROFILES:
    slug = p['id']
    name = p['name']
    kind = p['format'].upper()
    source = 'Board JSON or CSV' if slug == 'trello' else kind
    filename = sample(samples, p)
    if kind == 'MD':
        mapping = ('Use one Markdown checkbox per line. Checked tasks map to a completed status. '
                   'Unchecked tasks are open. Check the preview before importing.\n\n'
                   '```markdown\n- [ ] Review the rollout plan\n- [x] Confirm the pilot group\n```')
    else:
        mapping = '| Source column | Dayguild field |\n| --- | --- |\n'
        mapping += '\n'.join(f'| `{col}` | {field} |' for col, field in zip(p['columns'], fields, strict=True))
    pages.append(f"""## {name}

**Read** · {source} &nbsp; / &nbsp; **Write** · {kind} &nbsp; / &nbsp; **Preset** · `{slug}`

### Extract from {name}

{p['step']}

### Import into Dayguild

Choose the destination project, open **Import** and select **{name}**. Match the file to the preset. The offline sample is `samples/{filename}`.

{mapping}

**Check the preview** · {p['check']}

### Export from Dayguild

Filter a project view. Choose **Export → Export for another product → {name} → Download file**. {p['out']}

[Product reference]({p['source']})""")
(output / 'transfers.md').write_text('# Product mappings\n\n' + '\n\n'.join(pages) + '\n', encoding='utf-8')
