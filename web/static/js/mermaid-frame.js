// Runs inside the sandboxed /render/mermaid frame: Mermaid needs inline
// styles to lay out text, which the main page's CSP rightly forbids. The
// frame has no access to the note page; it only turns source into SVG.
(function () {
  'use strict';
  window.addEventListener('message', function (e) {
    var d = e.data || {};
    if (d.type !== 'nh-mermaid' || e.source !== window.parent) return;
    window.mermaid.render('m' + d.id, String(d.src)).then(function (r) {
      // Mermaid gives HTML text, where <br> and &nbsp; are fine; the picture is read as XML, where they are errors.
      var svg = new DOMParser().parseFromString(r.svg, 'text/html').querySelector('svg');
      // Mermaid says "as wide as there is room"; the size it was drawn for is in the viewBox. Without it two boxes fill the page.
      var size = svg.viewBox.baseVal;
      if (size && size.width) { svg.setAttribute('width', Math.ceil(size.width)); svg.setAttribute('height', Math.ceil(size.height)); }
      e.source.postMessage({ type: 'nh-mermaid', id: d.id, svg: new XMLSerializer().serializeToString(svg) }, '*');
    }, function (err) {
      e.source.postMessage({ type: 'nh-mermaid', id: d.id, error: String(err && err.message || err) }, '*');
    });
  });
  // One look, on a white card: it can be read in light and dark, after a change of theme and on paper.
  window.mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'default' });
  window.parent.postMessage({ type: 'nh-mermaid-ready' }, '*');
})();
