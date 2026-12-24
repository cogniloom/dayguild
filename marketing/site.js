'use strict';
// A self-contained example. No model calls, accounts or tracking.
const one = selector => document.querySelector(selector);
const all = selector => document.querySelectorAll(selector);
const menu = one('#menu');
const nav = one('#links');
function showMenu(open) {
    menu.setAttribute('aria-expanded',String(open));
    nav.classList.toggle('open',open);
}
menu.addEventListener('click',()=>showMenu(!nav.classList.contains('open')));
document.addEventListener('click',e=>{if(!menu.contains(e.target))showMenu(false);});
document.addEventListener('keydown',e=>{
    if(e.key==='Escape'&&nav.classList.contains('open')) {showMenu(false);menu.focus();}
});
if (one('.ticket')) setupExample();
function setupExample() {
const question=one('[data-answer]').textContent;
const draft=one('#draft').textContent;
const steps=all('.step-title');
function step(n,moveFocus=false) {
    steps.forEach((button,index)=>{
        button.setAttribute('aria-expanded',String(index===n));
        document.getElementById(button.getAttribute('aria-controls')).hidden=index!==n;
    });
    all('[data-view]').forEach(view=>view.hidden=Number(view.dataset.view)!==n);
    one('#tour-state').textContent=['Assigned','Needs input','In review'][n];
    one('#approve').parentElement.hidden=false;
    one('#accepted').hidden=true;
    if(moveFocus){
        const target=window.matchMedia('(max-width:760px)').matches ? one('#preview') : steps[n];
        target.focus({preventScroll:true});
        target.scrollIntoView({block:'nearest'});
    }
}
all('[data-go]').forEach(button=>button.addEventListener('click',()=>{
    step(Number(button.dataset.go), !button.classList.contains('step-title'));
}));
function answer(include) {
    one('#draft').textContent=draft+(include?' The new team price takes effect on your next renewal.':'');
    one('[data-answer]').textContent=include
        ?'I added a note about the new team price. Your draft is ready to review.'
        :'I kept the update focused on CSV exports and filters. Your draft is ready.';
    one('[data-state]').textContent='In review';
    one('.ticket i').className='dot';
    one('.ticket .decide').hidden=true;
    one('.see-draft').hidden=false;
}
all('[data-price]').forEach(button=>button.addEventListener('click',()=>{
    const hero=button.closest('.ticket');
    answer(button.dataset.price==='yes');
    step(2,!hero);
    if(hero)one('.see-draft').focus({preventScroll:true});
}));
one('.see-draft').addEventListener('click',e=>{
    e.preventDefault();
    step(2);
    one('#preview').focus({preventScroll:true});
    one('#preview').scrollIntoView({block:'center'});
});
one('#approve').addEventListener('click',()=>{
    one('#approve').parentElement.hidden=true;
    one('#accepted').hidden=false;
    one('#tour-state').textContent='Done';
    one('[data-state]').textContent='Done';
    one('[data-answer]').textContent='You approved the draft. The final release notes are on the task.';
    one('.ticket i').className='dot';
    one('.ticket .decide').hidden=true;
    one('.see-draft').hidden=true;
    one('#accepted').focus({preventScroll:true});
});
all('[data-reset]').forEach(button=>button.addEventListener('click',()=>{
    step(0,!button.closest('.ticket'));
    one('#draft').textContent=draft;
    one('[data-answer]').textContent=question;
    one('[data-state]').textContent='In progress';
    one('.ticket i').className='run';
    one('.ticket .decide').hidden=false;
    one('.see-draft').hidden=true;
}));
}
