import { request } from './api.js';
import type { Resource, WorkRecord } from './types.js';
import { errorMessage, field, formDialog, input, option, options, toast, value } from './ui.js';

type Rule = {version:number; target:string; count:number; unit:string; next?:string; trail?:string[]};
const units = ['minutes', 'hours', 'days'];
const route = '/guild/inactivity';
const specialist = (r:Resource) => r.kind === 'agent' && !r.archived && !r.userId && r.id !== 'dawn';

export function inactivityTargets(resources:Resource[], r:WorkRecord, rule:Rule) {
    return resources.filter(a => specialist(a) && !r.assignees?.includes(a.id) && !rule.trail?.includes(a.id));
}

export function inactivityFields(rule:Rule, targets:Resource[]) {
    const unavailable = rule.target && !targets.some(a => a.id === rule.target);
    return field('After', input('count', rule.count || 1, 'number', 'min="1" step="1" required')) +
        field('Without an update', '<select name="unit">' + options(units, rule.unit || 'minutes') + '</select>') +
        field('Assign to', '<select name="target">' + option('', 'Disable rule', rule.target) +
            (unavailable ? '<option selected value="-">Unavailable agent</option>' : '') +
            targets.map(a => option(a.id, a.name, rule.target)).join('') + '</select>') +
        (targets.length ? '' : '<p>No other eligible specialist is available.</p>') +
        '<p>The clock starts at assignment. Progress, a status change or a new work diff resets it. Existing tasks without a clock start when you enable the rule.</p>' +
        '<p>Only unstarted work can move. Active runs, holds, decisions and approval requests stay in place. If overdue, the task may move immediately.</p>' +
        '<p>Reassigning or retrying the task turns off this rule. The new agent uses your connected account and existing permissions.</p>';
}

export function inactivityChange(rule:Rule, targets:Resource[], target:string, count:number, unit:string) {
    if (!target) return {version:rule.version, action:'disable'};
    if (!targets.some(a => a.id === target)) throw new Error('Choose an available specialist or disable the rule.');
    if (!Number.isSafeInteger(count) || count < 1 || !units.includes(unit)) throw new Error('Enter a positive whole number and choose a unit.');
    return {version:rule.version, action:'arm', target, count, unit};
}

function deadline(rule:Rule) {
    if (!rule.next) return 'Rule disabled';
    const due = new Date(rule.next);
    return (due.getTime() <= Date.now() ? 'Overdue since ' : 'Next reassignment ') + due.toLocaleString();
}

export function addInactivityControl(form:HTMLFormElement, record:WorkRecord, resources:Resource[]) {
    const assigned = record.assignees;
    if (record.kind !== 'task' || assigned?.length !== 1 || !resources.some(r => r.id === assigned[0] && specialist(r))) return;
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn small';
    button.textContent = 'Inactivity reassignment';
    form.querySelector('[name="assignees"]')?.closest('.field')?.append(button);
    button.onclick = async () => {
        const task = {id:record.id, recordVersion:record.version};
        const dirty = () => form.closest('dialog')?.dataset.dirty === 'true';
        button.disabled = true;
        try {
            if (dirty()) throw new Error('Save task changes before editing the rule.');
            const current = await request<Rule>(route, 'POST', {...task, action:'read'});
            if (!form.isConnected || dirty()) return;
            const targets = inactivityTargets(resources, record, current);
            formDialog('Inactivity reassignment', inactivityFields(current, targets), async f => {
                const change = inactivityChange(current, targets, value(f, 'target'), Number(value(f, 'count')), value(f, 'unit'));
                const saved = await request<Rule>(route, 'POST', {...task, ...change});
                toast(deadline(saved));
            }, {subtitle:deadline(current), submit:'Save rule', projectId:record.baseId});
        } catch (error) {
            toast(errorMessage(error), 'error');
        } finally {
            button.disabled = false;
        }
    };
}
