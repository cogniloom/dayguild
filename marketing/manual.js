'use strict';
const searchBox = document.querySelector('[data-find]');
if (searchBox) {
    const normalize = value => value.toLowerCase().replace(/[-_]/g, ' ');
    const topics = [...document.querySelectorAll('[data-topic]')].map(entry => ({
        entry,
        text: normalize([entry.textContent, entry.pathname, entry.dataset.words || ''].join(' '))
    }));
    const filter = () => {
        const words = normalize(searchBox.value).trim().split(/\s+/).filter(Boolean);
        let count = 0;
        for (const {entry, text} of topics) {
            entry.hidden = !words.every(word => text.includes(word));
            if (!entry.hidden) count++;
        }
        for (const group of document.querySelectorAll('[data-group]')) {
            group.hidden = !group.querySelector('[data-topic]:not([hidden])');
        }
        const shortcuts = document.querySelector('[data-shortcuts]');
        if (shortcuts) shortcuts.hidden = words.length > 0;
        document.querySelector('[data-count]').textContent = words.length
            ? count ? count + ' matching guide' + (count === 1 ? '' : 's') : 'No matches. Try a product name or a shorter search.'
            : '';
    };
    searchBox.addEventListener('input', filter);
    window.addEventListener('pageshow', filter);
    filter();
}

for (const block of document.querySelectorAll('.snippet')) {
    const code = block.querySelector('code');
    const button = document.createElement('button');
    button.type = 'button';
    button.textContent = 'Copy';
    const result = document.createElement('span');
    result.setAttribute('role', 'status');
    let timer;
    button.addEventListener('click', async () => {
        clearTimeout(timer);
        try {
            await navigator.clipboard.writeText(code.textContent);
            result.textContent = 'Copied';
        } catch {
            const range = document.createRange();
            range.selectNodeContents(code);
            const selection = window.getSelection();
            selection.removeAllRanges();
            selection.addRange(range);
            result.textContent = 'Selected. Copy manually.';
        }
        timer = setTimeout(() => { result.textContent = ''; }, 3000);
    });
    block.querySelector('span').append(result, button);
}
