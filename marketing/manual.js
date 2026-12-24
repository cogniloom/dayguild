'use strict';
const searchBox=document.querySelector('[data-find]');
if (searchBox) {
    const topics=[...document.querySelectorAll('[data-topic]')];
    searchBox.addEventListener('input',()=>{
        const words=searchBox.value.trim().toLowerCase().split(/\s+/);
        let count=0;
        for(const entry of topics){
            const text=(entry.textContent+' '+entry.pathname.replaceAll('-',' ')).toLowerCase();
            entry.hidden=!words.every(word=>text.includes(word));
            if(!entry.hidden) count++;
        }
        for(const group of document.querySelectorAll('[data-group]'))group.hidden=!group.querySelector('[data-topic]:not([hidden])');
        document.querySelector('[data-count]').textContent=searchBox.value.trim() ? count ? count+' matching guide'+(count===1?'':'s') : 'No matches. Try a product name or a shorter search.' : '';
    });
}
