import type { FieldAccess } from './types.js';
export function hiddenField(access: FieldAccess | undefined, field: string): boolean {
    return !!access?.hidden.includes(field === 'estimate' && access.hidden.includes('rollupEstimate') ? 'rollupEstimate' : field);
}
export function writableField(access: FieldAccess | undefined, field: string): boolean {
    return !access || !access.hidden.includes(field) && access.writable.includes(field);
}
/** Restore read-only inputs and send only null placeholders for unreadable fields. */
export function protectedEdit<T extends object>(original: T, changed: T, access?: FieldAccess): T {
    const next = structuredClone(changed) as Record<string, unknown>;
    const prior = original as Record<string, unknown>;
    delete next.fieldAccess;
    if (!access) return next as T;
    const fields = { ...(next.fields as Record<string, unknown> || {}) };
    const oldFields = prior.fields as Record<string, unknown> || {};
    for (const name of Object.keys(prior)) {
        if (name === 'fields' || name === 'fieldAccess') continue;
        if (access.hidden.includes(name)) next[name] = null;
        else if (!['parentId','position','archived'].includes(name) && !access.writable.includes(name)) next[name] = prior[name];
    }
    for (const name of new Set([...Object.keys(oldFields), ...Object.keys(fields)])) {
        const key = 'fields.' + name;
        if (access.hidden.includes(key)) fields[name] = null;
        else if (!access.writable.includes(key)) {
            if (Object.hasOwn(oldFields,name)) fields[name] = oldFields[name]; else delete fields[name];
        }
    }
    if (Object.hasOwn(next,'fields')) next.fields = fields;
    return next as T;
}
/** Disabled inputs never retain or reveal an unreadable value. */
export function applyFieldControls(form: HTMLFormElement, access?: FieldAccess): void {
    if (!access) return;
    const seen = new Set<Element>();
    for (const control of form.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>('input[name],select[name],textarea[name]')) {
        const field = control.name.startsWith('custom:') ? 'fields.' + control.name.slice(7) : control.name;
        if (writableField(access, field) || !access.hidden.includes(field) && !['title','description','kind','status','priority','assignees','estimate','start','notBefore','due','deadline','progress','tags','budget','rate'].includes(field) && !field.startsWith('fields.')) continue;
        control.disabled = true;
        control.required = false;
        const wrapper = control.closest('.field');
        if (!wrapper || seen.has(wrapper)) continue;
        seen.add(wrapper);
        const note = document.createElement('small');
        note.className = 'field-restricted';
        note.textContent = access.hidden.includes(field) ? 'Restricted · you cannot read this value' : 'Read only · your role cannot change this value';
        wrapper.append(note);
        if (access.hidden.includes(field)) {
            for (const item of wrapper.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>('input,select,textarea')) {item.value=''; item.disabled=true; item.required=false; item.hidden=true;}
            wrapper.querySelectorAll('button,.relation-value').forEach(item=>{(item as HTMLElement).hidden=true;});
        }
    }
    for (const button of form.querySelectorAll<HTMLButtonElement>('[data-relation-edit]')) {
        const field = 'fields.'+button.dataset.relationEdit;
        if (!writableField(access,field)) button.disabled=true;
        if (access.hidden.includes(field)) {const wrapper=button.closest('.field');if(wrapper) {const note=document.createElement('small');note.className='field-restricted';note.textContent='Restricted · you cannot read this value';wrapper.append(note);button.hidden=true;wrapper.querySelector<HTMLElement>('[data-relation-summary]')?.replaceChildren();}}
    }
}
