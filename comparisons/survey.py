"""Reproduce the selection from the public 2025 chart. No individual responses."""
import json
from pathlib import Path
import re
import sys

SURVEY = 'https://survey.stackoverflow.co/2025/technology/#1-code-documentation-and-collaboration-tools'
DATA = Path(__file__).with_name('survey.json')

# The survey also covers general documentation formats and specialist tools.
# Keep products that provide a way to plan work and track tasks or project status.
EXCLUDE = {'Markdown File', 'Wikis', 'Google Colab', 'Doxygen', 'Stack Overflow for Teams'}
NAMES = {'Azure Devops':'Azure DevOps', 'Monday.com':'monday.com',
         'Clickup':'ClickUp', 'Lucid (includes Lucidchart)':'Lucid'}

def selected():
    source=json.loads(DATA.read_text())
    assert len(source['entries'])==25 and source['total']==30065
    rows=[(NAMES.get(k,k),v) for k,v in source['entries'].items() if k not in EXCLUDE]
    assert len(rows)==20
    return sorted(rows, key=lambda row:-row[1])

if __name__ == '__main__':
    source = Path(sys.argv[1]).read_text()
    table = source.split('datasets:{OfficeStackAsync:{name:"All Respondents",total_respondents:',1)[1].split(']},OfficeStackAsync_prof:',1)[0]
    entries = {name:int(count) for name,count in re.findall(r'response:"([^"]+)",frequency:(\d+),percent:', table)}
    assert len(entries)==25 and EXCLUDE.issubset(entries)
    snap = {'source':SURVEY, 'total':int(table.split(',')[0]), 'entries':entries}
    if '--write' in sys.argv:
        DATA.write_text(json.dumps(snap,indent=2)+'\n')
    assert json.loads(DATA.read_text()) == snap
    print('Confirmed 25 aggregate counts and',len(selected()),'project and work planning tools')
