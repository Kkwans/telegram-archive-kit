// Draw only from the viewer's already-decoded surfaces. No pixel readback
// or additional image/video request, including for opaque file: origins.
(() => {
  'use strict';
  function paint(layer, source) {
    const canvas = layer.querySelector('canvas:not(.lit)');
    try {
      const ctx = canvas?.getContext('2d');
      if (!ctx) return false;
      canvas.width = 112;
      canvas.height = 80;
      ctx.filter = 'blur(7px) saturate(1.5)';
      ctx.drawImage(source, -12, -12, 136, 104);
    } catch { return false }
    layer.querySelector('.lit')?.classList.remove('lit');
    canvas.classList.add('lit');
    return true;
  }
  window.TAKMediaLight = {paint};

  // In Prism, stay outside both the media box and its gesture handlers.
  // Its embedded and standalone viewers mount their media differently.
  function attach() {
    const surface = document.querySelector('.tak-global-lightbox .tak-lb-content, #lightbox-content');
    if (!surface) return;
    const viewer = surface.closest('.tak-global-lightbox, #lightbox');
    if (!viewer || viewer.querySelector('.tak-ambient')) return;
    const layer = document.createElement('div');
    layer.className = 'tak-ambient';
    layer.setAttribute('aria-hidden', 'true');
    layer.append(document.createElement('canvas'), document.createElement('canvas'));
    const shade = viewer.querySelector('.tak-lb-shade');
    if (shade) shade.after(layer);
    else viewer.prepend(layer);

    let last, sampled, timer;
    const clear = () => {
      clearTimeout(timer);
      last = sampled = null;
      layer.querySelector('.lit')?.classList.remove('lit');
    };
    const update = () => {
      if (viewer.hidden || (viewer.id === 'lightbox' && !viewer.classList.contains('active'))) {
        clear();
        return;
      }
      const video = surface.querySelector('video');
      const image = surface.querySelector('img');
      const src = video?.readyState >= 2 && video.videoWidth ? video :
        image?.complete && image.naturalWidth ? image : null;
      clearTimeout(timer);
      if (!src) {
        // Keep a short transition while a replacement loads, never stale art on an error.
        timer = setTimeout(clear, 420);
        return;
      }
      if (last === src) return;
      if (paint(layer, src)) last = src;
    };
    for (const event of ['load', 'loadeddata', 'canplay', 'error']) {
      surface.addEventListener(event, update, true);
    }
    // A black first frame should not darken the whole playback. One later
    // sample is enough; there is no per-frame animation or second player.
    surface.addEventListener('timeupdate', e => {
      const v = e.target;
      if (v.tagName !== 'VIDEO' || v === sampled || v.readyState < 2 ||
          v.currentTime < .25 || !surface.contains(v) || viewer.hidden) return;
      if (paint(layer, v)) last = sampled = v;
    }, true);
    const watcher = new MutationObserver(update);
    watcher.observe(surface, {childList:true, subtree:true, attributes:true, attributeFilter:['src']});
    watcher.observe(viewer, {attributes:true, attributeFilter:['class','hidden']});
    update();
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', attach, {once:true});
  else attach();
})();
