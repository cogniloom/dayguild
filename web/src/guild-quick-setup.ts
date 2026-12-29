import {portrait} from './dawn.js';
import type {Guild} from './guild-state.js';
import {esc} from './ui.js';

function freshSetup(g:Guild) {
    return g.owner&&!g.setup.done&&g.setup.step===0&&!g.setup.answers.length&&g.setup.version>0;
}

// Keep the saved wizard intact for anyone who already started it.
export function quickSetup(g:Guild,detailed:string) {
    if(!freshSetup(g))return detailed;
    const a=g.assistant;
    const needs=[];
    if(!a.paired||!a.connected)needs.push('connect Codex');
    if(!a.background)needs.push('allow background work');
    return `<article class="g-card g-welcome">
        <div class="dawn-presence">
            <div class="dawn-art">${portrait('welcome')}</div>
            <div><h2>Start a project in ${esc(g.name)}</h2>
                <p>Your goal becomes the first shared task. We’ll add Scout, a virtual project specialist, to do the work. Dawn coordinates.</p></div>
        </div>
        <form data-op="quick-setup">
            <input type="hidden" name="guildId" value="${esc(g.id)}">
            <input type="hidden" name="version" value="${esc(g.setup.version)}">
            <label class="field"><span>First goal</span>
                <textarea required name="goal" rows="3" maxlength="1800" placeholder="Fix CSV exports and check that commas survive a round trip."></textarea>
            </label>
            <details><summary>Project name · defaults to the first line</summary>
                <label class="field"><span>Project name</span><input type="text" name="projectName" maxlength="120" placeholder="Use the first line of your goal"></label>
            </details>
            <small>${needs.length?`Scout will wait until you ${needs.join(' and ')}.`:'Scout will use your connected Codex allowance when the runner is available.'} Keep secrets out of shared tasks.</small>
            <button type="submit" class="btn primary">Create project and assign to Scout</button>
        </form>
        <details data-detailed-setup><summary>Set up step by step without assigning work</summary>${detailed}</details>
    </article>`;
}

export function quickSetupPayload(g:Guild,data:FormData) {
    const version=Number(data.get('version'));
    if(!freshSetup(g)||version!==g.setup.version||data.get('guildId')!==g.id)
        throw new Error('Setup changed. Refresh to see the latest workspace.');
    const goal=String(data.get('goal')||'').trim();
    const projectName=String(data.get('projectName')||'').trim();
    const bytes=new TextEncoder();
    if(!goal||bytes.encode(goal).length>1800||goal.includes('\0'))
        throw new Error('Describe your first task in up to 1,800 bytes.');
    if(bytes.encode(projectName).length>120||/[\0\r\n\t]/.test(projectName))
        throw new Error('Use a single-line project name of up to 120 bytes.');
    return {quick:{guildId:g.id,version,goal,projectName,team:true}};
}
