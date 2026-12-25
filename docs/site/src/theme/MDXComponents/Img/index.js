import React, {useEffect, useRef, useState} from 'react';
import {createPortal} from 'react-dom';

// Keep the link usable before hydration and never nest a dialog inside a paragraph.
export default function Figure({src, alt, ...props}) {
  const panel = useRef(null);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (open) panel.current.showModal();
  }, [open]);
  function enlarge(event) {
    if (!window.HTMLDialogElement || event.ctrlKey || event.metaKey || event.shiftKey) return;
    event.preventDefault();
    setOpen(true);
  }
  return <>
    <a className="figure-link" href={src} onClick={enlarge} aria-label={'Enlarge ' + alt}>
      <img {...props} decoding="async" loading="lazy" alt={alt} src={src} />
    </a>
    {open && createPortal(
      <dialog className="figure-viewer" aria-label={alt} ref={panel} onClose={() => setOpen(false)}
              onClick={event => { if (event.target === panel.current) panel.current.close(); }}>
        <div>
          <a href={src} target="_blank" rel="noopener noreferrer">Original image</a>
          <button type="button" onClick={() => panel.current.close()}>Close ×</button>
        </div>
        <img src={src} alt={alt} />
      </dialog>, document.body)}
  </>;
}
