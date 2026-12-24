'use strict';

const search = document.querySelector('#tool-search');
if (search) {
    const panel = document.querySelector('.filters');
    const reset = document.querySelector('#clear');
    const tabs = [...panel.querySelectorAll('[data-group]')];
    const rows = [...document.querySelectorAll('#tools li')];
    let group = '';
    function filter() {
        const query = search.value.trim().toLowerCase();
        let count = 0;
        for (const row of rows) {
            row.hidden = !!(group && row.dataset.group !== group) ||
                !row.querySelector('.product strong').textContent.toLowerCase().includes(query);
            if (!row.hidden) count++;
        }
        for (const button of tabs) {
            button.setAttribute('aria-pressed',String(button.dataset.group===group));
        }
        document.querySelector('#matches').textContent = count + (count === 1 ? ' tool' : ' tools');
        document.querySelector('#empty').hidden = count !== 0;
        reset.hidden = !group && !search.value;
    }
    function clear() {
        group = search.value = '';
        filter();
        search.focus();
    }
    for (const tab of tabs) tab.addEventListener('click', () => {
        group = tab.dataset.group;
        filter();
    });
    search.addEventListener('input', filter);
    reset.addEventListener('click', clear);
    document.querySelector('#reset-all').addEventListener('click', clear);
    panel.hidden = search.parentElement.hidden = false;
    window.addEventListener('pageshow', filter);
    filter();
}

const periods = document.querySelector('#periods');
if (periods) {
    periods.hidden = false;
    periods.addEventListener('click', event => {
        const mode = event.target.dataset.period;
        if (!mode) return;
        periods.querySelectorAll('button').forEach(button => button.setAttribute('aria-pressed',String(button.dataset.period === mode)));
        document.querySelectorAll('.per').forEach(node => node.textContent = '/ ' + mode);
        const price = document.querySelector('[data-month]');
        price.textContent = price.dataset[mode];
    });
}

for (const button of document.querySelectorAll('.copy')) {
    if (!navigator.clipboard?.writeText) continue;
    button.hidden = false;
    button.addEventListener('click',async ()=>{
        const code = button.previousElementSibling;
        try {
            await navigator.clipboard.writeText(code.textContent);
            button.textContent='Copied';
        } catch {
            const range=document.createRange();
            range.selectNodeContents(code);
            const selection=window.getSelection();
            selection.removeAllRanges();
            selection.addRange(range);
            button.textContent='Selected';
        }
        setTimeout(()=>{button.textContent='Copy'},3000);
    });
}
