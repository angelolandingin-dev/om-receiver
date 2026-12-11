/* View controls for the image lightbox: rotate, flip, zoom, pan.
 *
 * Presentation only. Nothing is re-encoded and no file is written; the picture
 * on screen is the same bytes the app already had.
 *
 * window.OutpostPhotoViewer.{init,open,close,reset}
 */
(function () {
  const view = { rot: 0, flipH: false, flipV: false, zoom: 1, pan: { x: 0, y: 0 } };
  const MAX_ZOOM = 6;
  let els = null;

  function find() {
    return {
      backdrop: document.getElementById("lightboxBackdrop"),
      stage: document.querySelector(".lightbox-stage"),
      img: document.getElementById("lightboxImg"),
      title: document.getElementById("lightboxTitle"),
      zoomLabel: document.getElementById("lbZoomReset"),
    };
  }

  function apply() {
    if (!els || !els.img) return;
    const rot = ((view.rot % 360) + 360) % 360;
    const quarter = rot === 90 || rot === 270;
    els.img.style.transform =
      `translate(${view.pan.x}px, ${view.pan.y}px) rotate(${rot}deg) ` +
      `scale(${view.zoom * (view.flipH ? -1 : 1)}, ${view.zoom * (view.flipV ? -1 : 1)})`;
    // A quarter-turned image is laid out sideways; swapping the box keeps it
    // inside the stage instead of overflowing the bar.
    els.img.style.maxWidth = quarter ? "min(84vh, 100%)" : "100%";
    els.img.style.maxHeight = quarter ? "min(84vh, 100%)" : "76vh";
    els.img.classList.toggle("is-zoomed", view.zoom > 1.001);
    if (els.zoomLabel) els.zoomLabel.textContent = Math.round(view.zoom * 100) + "%";
  }

  function reset() {
    view.rot = 0;
    view.flipH = false;
    view.flipV = false;
    view.zoom = 1;
    view.pan = { x: 0, y: 0 };
    apply();
  }

  function zoomTo(next) {
    view.zoom = Math.min(MAX_ZOOM, Math.max(0.25, next));
    if (Math.abs(view.zoom - 1) < 0.001) view.pan = { x: 0, y: 0 };
    apply();
  }

  function open(src, title) {
    if (!els) init();
    if (!els || !els.img) return;
    els.img.src = String(src || "");
    if (els.title) els.title.textContent = title || "Image Preview";
    reset();
    els.backdrop.classList.remove("hidden");
  }

  function close() {
    if (!els) init();
    if (els && els.backdrop) els.backdrop.classList.add("hidden");
  }

  function isOpen() {
    return !!(els && els.backdrop && !els.backdrop.classList.contains("hidden"));
  }

  function bind(btn, fn) {
    const el = document.getElementById(btn);
    if (el) el.onclick = fn;
  }

  function init() {
    els = find();
    if (!els.backdrop || !els.stage || !els.img) return;

    bind("lbRotL", () => { view.rot -= 90; apply(); });
    bind("lbRotR", () => { view.rot += 90; apply(); });
    bind("lbFlipH", () => { view.flipH = !view.flipH; apply(); });
    bind("lbFlipV", () => { view.flipV = !view.flipV; apply(); });
    bind("lbZoomIn", () => zoomTo(view.zoom * 1.25));
    bind("lbZoomOut", () => zoomTo(view.zoom / 1.25));
    bind("lbZoomReset", () => { zoomTo(1); view.pan = { x: 0, y: 0 }; apply(); });

    const stage = els.stage;
    let drag = null;
    stage.addEventListener("pointerdown", (e) => {
      if (e.button !== 0 || view.zoom <= 1.001) return;
      drag = { x: e.clientX - view.pan.x, y: e.clientY - view.pan.y };
      try { stage.setPointerCapture(e.pointerId); } catch (_) {}
      stage.classList.add("is-dragging");
    });
    stage.addEventListener("pointermove", (e) => {
      if (!drag) return;
      view.pan = { x: e.clientX - drag.x, y: e.clientY - drag.y };
      apply();
    });
    const endDrag = () => {
      drag = null;
      stage.classList.remove("is-dragging");
    };
    stage.addEventListener("pointerup", endDrag);
    stage.addEventListener("pointercancel", endDrag);
    stage.addEventListener("dblclick", () => {
      zoomTo(view.zoom > 1.001 ? 1 : 2);
      if (view.zoom <= 1.001) view.pan = { x: 0, y: 0 };
      apply();
    });
    stage.addEventListener(
      "wheel",
      (e) => {
        if (!isOpen()) return;
        e.preventDefault();
        zoomTo(view.zoom * (e.deltaY < 0 ? 1.12 : 1 / 1.12));
      },
      { passive: false }
    );

    document.addEventListener("keydown", (e) => {
      if (!isOpen()) return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      const k = e.key.toLowerCase();
      if (k === "r") { view.rot += e.shiftKey ? -90 : 90; apply(); }
      else if (k === "h") { view.flipH = !view.flipH; apply(); }
      else if (k === "v") { view.flipV = !view.flipV; apply(); }
      else if (k === "+" || k === "=") zoomTo(view.zoom * 1.25);
      else if (k === "-") zoomTo(view.zoom / 1.25);
      else if (k === "0") { zoomTo(1); view.pan = { x: 0, y: 0 }; apply(); }
      else return;
      e.preventDefault();
    }, true);
  }

  window.OutpostPhotoViewer = {
    init,
    open,
    close,
    reset,
    zoomTo,
    _view: () => ({ ...view, pan: { ...view.pan } }),
    _apply: apply,
  };
})();
