import type { QueryDiagnostics } from './types.js';
import { esc, icon } from './ui.js';

const count = (value: number): string => Number.isSafeInteger(value) && value >= 0 ? value.toLocaleString('en-US') : 'Unavailable';

// The response contains only authorized work counts, never raw SQL, query text,
// hidden candidates, server paths or a tenant-wide record count.
export function renderQueryProfile(profile: QueryDiagnostics | undefined, matches: number): string {
    if (!profile || profile.engine !== 'indexed-graph') return '';
    const elapsed = Number.isFinite(profile.elapsedMs) && profile.elapsedMs >= 0 ? `${profile.elapsedMs.toFixed(1)} ms` : 'Unavailable';
    const metric = (label: string, value: string): string => `<div><dt>${esc(label)}</dt><dd>${esc(value)}</dd></div>`;
    return `<details class="query-profile"><summary>${icon('bolt')}<span>Query details</span><small>${count(profile.evaluatedRecords)} calculation items · ${esc(elapsed)}</small></summary><div class="query-profile-body"><header><h3>Project-scoped calculation</h3><span class="query-engine">Indexed read</span></header><p>Only permitted items in this scope and their calculation dependencies are evaluated. Totals cover every match, not just this page.</p><dl>${metric('Matching items', count(matches))}${metric('Scope candidates', count(profile.visibleCandidates))}${metric('Calculation items', count(profile.evaluatedRecords))}${metric('Time entries & links', count(profile.relatedRows))}${metric('Server time', elapsed)}</dl><p class="query-profile-note">Calculation items can include permitted parents, children, linked work and predecessors outside the selected base. This installation allows ${count(profile.maxRecords)} calculation items per read. A query above its budget fails without returning partial totals.</p></div></details>`;
}
