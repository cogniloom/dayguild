"""Mirror the marketing page at /site, using this app's own login routes."""
from pathlib import Path
import shutil
base=Path(__file__).resolve().parents[1]
src=base/'marketing'
dest=base/'web/public'
html=(src/'index.html').read_text().replace('href="/compare/"','href="https://dayguild.com/compare/"')
html=html.replace('href="/downloads/"','href="https://dayguild.com/downloads/"')
html=html.replace('href="/docs/','href="https://dayguild.com/docs/')
for path in ('/terms/', '/privacy/', '/imprint/'):
    html=html.replace('href="'+path,'href="https://dayguild.com'+path)
(dest/'site.html').write_text(html.replace('https://app.dayguild.com/guild/','/guild/'))
for name in ['site.css','site.js','assets/sunrise.webp','assets/lake.webp','assets/pines.webp','assets/dawn-guide.webp','assets/source-serif-normal.woff2','assets/source-serif-italic.woff2','assets/source-serif-LICENSE.txt']:
    shutil.copyfile(src/name,dest/name)
