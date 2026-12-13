// Page-side helper, evaluated in an isolated world of one frame. The page's own
// scripts cannot see it. Every entry point goes through call(), which returns
// {error:{code,message}} instead of throwing. Written for Chromium 103.
(function () {
  if (globalThis.__lugoNui) return;

  var refs = new Map(); // ref -> element, rebuilt by snapshot
  var ids = new WeakMap(); // element -> ref, stable while the document lives
  var counter = 0;
  var probe = null;

  var CONTENT_ROLES = { button: 1, link: 1, menuitem: 1, tab: 1, option: 1, checkbox: 1, radio: 1, heading: 1, switch: 1, treeitem: 1, columnheader: 1, cell: 1, gridcell: 1, menuitemcheckbox: 1, menuitemradio: 1 };
  var INTERACTIVE = { button: 1, link: 1, menuitem: 1, tab: 1, option: 1, checkbox: 1, radio: 1, switch: 1, textbox: 1, searchbox: 1, combobox: 1, listbox: 1, slider: 1, spinbutton: 1, treeitem: 1, menuitemcheckbox: 1, menuitemradio: 1 };
  var STRUCTURE = { list: 1, listitem: 1, dialog: 1, navigation: 1, main: 1, form: 1, table: 1, row: 1, progressbar: 1, meter: 1, img: 1, heading: 1, region: 1, menu: 1, menubar: 1, tablist: 1, toolbar: 1, status: 1, alert: 1, tooltip: 1, group: 1, columnheader: 1, cell: 1, gridcell: 1, iframe: 1 };
  var TAGS = { BUTTON: 'button', TEXTAREA: 'textbox', SELECT: 'combobox', IMG: 'img', UL: 'list', OL: 'list', LI: 'listitem', NAV: 'navigation', MAIN: 'main', FORM: 'form', TABLE: 'table', TR: 'row', TD: 'cell', TH: 'columnheader', PROGRESS: 'progressbar', METER: 'meter', DIALOG: 'dialog', IFRAME: 'iframe', H1: 'heading', H2: 'heading', H3: 'heading', H4: 'heading', H5: 'heading', H6: 'heading', OPTION: 'option' };
  var INPUT_ROLES = { checkbox: 'checkbox', radio: 'radio', button: 'button', submit: 'button', reset: 'button', image: 'button', range: 'slider', number: 'spinbutton', search: 'searchbox' };
  var STYLES = ['display', 'position', 'visibility', 'opacity', 'z-index', 'box-sizing', 'width', 'height', 'min-width', 'min-height', 'max-width', 'max-height', 'margin', 'padding', 'border', 'overflow', 'overflow-x', 'overflow-y', 'top', 'right', 'bottom', 'left', 'transform', 'pointer-events', 'cursor', 'flex', 'flex-direction', 'justify-content', 'align-items', 'gap', 'grid-template-columns', 'grid-template-rows', 'float', 'font-family', 'font-size', 'font-weight', 'line-height', 'color', 'background-color', 'background-image', 'white-space', 'text-overflow', 'clip-path'];

  function fail(code, message) { var e = new Error(message); e.code = code; return e; }
  function round(n) { return Math.round(n * 10) / 10; }
  function clean(s, n) {
    s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim();
    n = n || 80;
    return s.length > n ? s.slice(0, n - 1) + '…' : s;
  }
  function rectOf(el) {
    var r = el.getBoundingClientRect();
    return { x: round(r.left), y: round(r.top), w: round(r.width), h: round(r.height) };
  }
  function refOf(el) {
    var ref = ids.get(el);
    if (!ref) { ref = 'e' + (++counter); ids.set(el, ref); }
    refs.set(ref, el);
    return ref;
  }
  function parentOf(el) {
    return el.parentElement || (el.getRootNode && el.getRootNode().host) || null;
  }
  function describe(el) {
    if (!el) return '';
    var s = el.tagName.toLowerCase();
    if (el.id) s += '#' + el.id;
    if (typeof el.className === 'string' && el.className.trim()) s += '.' + el.className.trim().split(/\s+/).slice(0, 3).join('.');
    return s.length > 80 ? s.slice(0, 79) + '…' : s;
  }

  function roleOf(el) {
    var explicit = el.getAttribute('role');
    if (explicit) return explicit.trim().split(/\s+/)[0];
    var tag = el.tagName;
    if (tag === 'A') return el.hasAttribute('href') ? 'link' : '';
    if (tag === 'INPUT') return el.type === 'hidden' ? '' : INPUT_ROLES[el.type] || 'textbox';
    if (tag === 'SELECT') return el.multiple || el.size > 1 ? 'listbox' : 'combobox';
    if (el.isContentEditable && el.contentEditable !== 'inherit') return 'textbox';
    return TAGS[tag] || '';
  }
  function ownText(el) {
    var s = '';
    for (var n = el.firstChild; n; n = n.nextSibling) if (n.nodeType === 3) s += n.nodeValue + ' ';
    return clean(s, 120);
  }
  function contentText(el) {
    return clean(el.innerText !== undefined ? el.innerText : el.textContent);
  }
  function nameOf(el, role) {
    var s = el.getAttribute('aria-label');
    if (s && s.trim()) return clean(s);
    var by = el.getAttribute('aria-labelledby');
    if (by) {
      s = by.split(/\s+/).map(function (id) {
        var n = el.ownerDocument.getElementById(id);
        return n ? contentText(n) : '';
      }).join(' ');
      if (s.trim()) return clean(s);
    }
    if (el.labels && el.labels.length) {
      s = Array.prototype.map.call(el.labels, contentText).join(' ');
      if (s.trim()) return clean(s);
    }
    if (el.tagName === 'IMG' && el.alt) return clean(el.alt);
    if (el.tagName === 'INPUT' && /^(button|submit|reset)$/.test(el.type) && el.value) return clean(el.value);
    if (CONTENT_ROLES[role]) {
      s = contentText(el);
      if (s) return s;
    }
    s = el.getAttribute('title') || el.getAttribute('placeholder');
    return s ? clean(s) : '';
  }
  function valueOf(el) {
    var tag = el.tagName;
    if (tag === 'INPUT') {
      if (el.type === 'password') return el.value ? '•••' : '';
      if (/^(checkbox|radio|button|submit|reset|image)$/.test(el.type)) return '';
      return clean(el.value, 80);
    }
    if (tag === 'TEXTAREA') return clean(el.value, 80);
    if (tag === 'SELECT') return el.selectedOptions && el.selectedOptions.length ? clean(el.selectedOptions[0].text) : '';
    if (tag === 'PROGRESS' || tag === 'METER') return String(el.value);
    var now = el.getAttribute('aria-valuenow');
    if (now !== null) return now;
    if (el.isContentEditable && el.getAttribute('role') === 'textbox') return clean(el.textContent);
    return '';
  }
  function disabled(el) {
    return !!el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true';
  }
  function statesOf(el, role) {
    var st = [];
    if (disabled(el)) st.push('disabled');
    if (el.checked === true || el.getAttribute('aria-checked') === 'true') st.push('checked');
    else if (el.getAttribute('aria-checked') === 'mixed') st.push('mixed');
    if (el.selected === true || el.getAttribute('aria-selected') === 'true') st.push('selected');
    var expanded = el.getAttribute('aria-expanded');
    if (expanded) st.push(expanded === 'true' ? 'expanded' : 'collapsed');
    if (el.getAttribute('aria-pressed') === 'true') st.push('pressed');
    if (el.readOnly) st.push('readonly');
    if (el.required) st.push('required');
    if (el.getAttribute('aria-invalid') === 'true') st.push('invalid');
    if (el.getRootNode().activeElement === el) st.push('focused');
    return st;
  }

  function hiddenByOpacity(el) {
    for (var n = el; n; n = parentOf(n)) if (parseFloat(getComputedStyle(n).opacity) === 0) return true;
    return false;
  }
  function visible(el) {
    if (!el.isConnected) return false;
    var cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility !== 'visible') return false;
    var r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0 && !hiddenByOpacity(el);
  }
  function inViewport(r) {
    return r.right > 0 && r.bottom > 0 && r.left < innerWidth && r.top < innerHeight;
  }
  function deepPoint(x, y) {
    var el = document.elementFromPoint(x, y);
    while (el && el.shadowRoot) {
      var inner = el.shadowRoot.elementFromPoint(x, y);
      if (!inner || inner === el) break;
      el = inner;
    }
    return el;
  }
  function reaches(el, hit) {
    if (!hit) return false;
    if (el.contains(hit) || (el.shadowRoot && el.shadowRoot.contains(hit))) return true;
    for (var n = hit; n; n = parentOf(n)) if (n === el) return true;
    var label = hit.closest && hit.closest('label');
    return !!(label && el.labels && Array.prototype.indexOf.call(el.labels, label) >= 0);
  }

  // inspect measures one element the way a user would act on it.
  function inspect(el, scroll) {
    var r = el.getBoundingClientRect();
    if (scroll && r.width > 0 && r.height > 0 && !inViewport(r)) {
      el.scrollIntoView({ block: 'center', inline: 'center' });
      r = el.getBoundingClientRect();
    }
    var role = roleOf(el);
    var out = { ref: refOf(el), tag: el.tagName.toLowerCase(), role: role, name: nameOf(el, role), rect: rectOf(el), visible: visible(el), enabled: !disabled(el), editable: false };
    out.editable = el.tagName === 'TEXTAREA' || (el.tagName === 'INPUT' && !/^(checkbox|radio|button|submit|reset|image|range|color|file)$/.test(el.type)) || el.isContentEditable;
    if (out.visible) {
      var left = Math.max(r.left, 0), top = Math.max(r.top, 0);
      var right = Math.min(r.right, innerWidth), bottom = Math.min(r.bottom, innerHeight);
      out.inViewport = right > left && bottom > top;
      out.center = { x: round((left + right) / 2), y: round((top + bottom) / 2) };
      if (out.inViewport) {
        var hit = deepPoint(out.center.x, out.center.y);
        if (!reaches(el, hit)) out.covered = { by: describe(hit), ref: hit ? refOf(hit) : '' };
      }
    }
    return out;
  }

  function allElements(root) {
    var list = [];
    (function collect(node) {
      var all = node.querySelectorAll('*');
      for (var i = 0; i < all.length; i++) {
        list.push(all[i]);
        if (all[i].shadowRoot) collect(all[i].shadowRoot);
      }
    })(root || document);
    return list;
  }
  function interactiveAncestor(el) {
    for (var n = el; n; n = parentOf(n)) if (INTERACTIVE[roleOf(n)]) return n;
    return el;
  }
  function matches(spec) {
    if (spec.ref) {
      var el = refs.get(spec.ref);
      if (!el || !el.isConnected) throw fail('not_found', 'ref ' + spec.ref + ' is stale: take a new nui.snapshot');
      return [el];
    }
    if (spec.selector) {
      try { return Array.prototype.slice.call(document.querySelectorAll(spec.selector)); }
      catch (e) { throw fail('invalid_argument', 'invalid selector: ' + e.message); }
    }
    var wantName = spec.name ? spec.name.toLowerCase().trim() : '';
    var wantText = spec.text ? spec.text.toLowerCase().replace(/\s+/g, ' ').trim() : '';
    var found = [];
    allElements().forEach(function (el) {
      var role = roleOf(el);
      if (spec.role && role !== spec.role) return;
      if (!spec.role && wantName && !INTERACTIVE[role] && !STRUCTURE[role]) return;
      if (wantName) {
        var name = nameOf(el, role).toLowerCase();
        if (spec.exact ? name !== wantName : name.indexOf(wantName) < 0) return;
      }
      if (wantText) {
        var text = contentText(el).toLowerCase();
        if (spec.exact ? text !== wantText : text.indexOf(wantText) < 0) return;
        // Keep the deepest element, then promote it to its control.
        var deeper = Array.prototype.some.call(el.children, function (c) { return contentText(c).toLowerCase().indexOf(wantText) >= 0; });
        if (deeper && !spec.exact) return;
      }
      found.push(el);
    });
    if (wantText && !spec.role && !wantName) {
      found = found.map(interactiveAncestor).filter(function (el, i, a) { return a.indexOf(el) === i; });
    }
    return found;
  }

  function find(spec) {
    if (!spec.ref && !spec.selector && !spec.role && !spec.name && !spec.text) throw fail('invalid_argument', 'give ref, selector, role, name or text');
    var list = matches(spec);
    var shown = spec.ref ? list : list.filter(visible);
    if (shown.length > 1 && !spec.lenient) {
      return { status: 'ambiguous', count: shown.length, candidates: shown.slice(0, 8).map(function (el) { return inspect(el, false); }) };
    }
    if (!list.length) return { status: 'none' };
    var el = shown.length ? shown[0] : list[0];
    var info = inspect(el, !!spec.scroll && shown.length > 0);
    return { status: shown.length ? 'ok' : 'hidden', count: list.length, element: info };
  }

  // snapshot ---------------------------------------------------------------

  function snapshot(arg) {
    refs.clear();
    var root = document.body || document.documentElement;
    if (arg.selector) {
      try { root = document.querySelector(arg.selector); } catch (e) { throw fail('invalid_argument', 'invalid selector: ' + e.message); }
      if (!root) throw fail('not_found', 'no element matches ' + arg.selector);
    }
    var lines = [], max = arg.maxNodes || 400, truncated = false;

    function emit(el, depth, role, name, extra) {
      if (lines.length >= max) { truncated = true; return false; }
      var line = new Array(depth + 1).join('  ') + '- ' + role;
      if (name) line += ' "' + name.replace(/"/g, "'") + '"';
      if (extra.value) line += ' value="' + extra.value.replace(/"/g, "'") + '"';
      if (extra.states && extra.states.length) line += ' [' + extra.states.join(',') + ']';
      var r = el.getBoundingClientRect();
      lines.push(line + ' ' + refOf(el) + ' @' + Math.round(r.left) + ',' + Math.round(r.top) + ' ' + Math.round(r.width) + 'x' + Math.round(r.height));
      return true;
    }
    function walk(el, depth) {
      if (truncated || el.nodeType !== 1) return;
      var cs = getComputedStyle(el);
      if (cs.display === 'none' || el.getAttribute('aria-hidden') === 'true' || parseFloat(cs.opacity) === 0 || /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE|HEAD)$/.test(el.tagName)) return;
      var r = el.getBoundingClientRect();
      var boxed = cs.display !== 'contents' && r.width > 0 && r.height > 0;
      var role = boxed && cs.visibility === 'visible' ? roleOf(el) : '';
      var clickable = false;
      if (boxed && !role && cs.cursor === 'pointer') {
        var up = el.parentElement;
        clickable = !up || getComputedStyle(up).cursor !== 'pointer';
        if (clickable) role = 'clickable';
      }
      var states = [];
      if (role) {
        states = statesOf(el, role);
        if (!inViewport(r)) states.push('offscreen');
        var name = nameOf(el, role);
        if (!emit(el, depth, role, name, { value: valueOf(el), states: states })) return;
        if (CONTENT_ROLES[role] || clickable && name) return;
        if (role === 'iframe') return;
        depth++;
      } else if (boxed && cs.visibility === 'visible') {
        var text = ownText(el);
        if (text && !emit(el, depth, 'text', text, {})) return;
      }
      var kids = el.shadowRoot ? el.shadowRoot.children : el.children;
      for (var i = 0; i < kids.length; i++) walk(kids[i], depth);
    }
    walk(root, 0);
    return { url: location.href, title: document.title, viewport: { w: innerWidth, h: innerHeight }, nodes: lines.length, truncated: truncated, tree: lines.join('\n') };
  }

  // probes confirm that an input reached the page ------------------------------

  function startProbe(arg) {
    stopProbe();
    var el = arg.ref ? refs.get(arg.ref) : null;
    var counts = {};
    var listener = function (e) {
      if (!el || e.composedPath().indexOf(el) >= 0) counts[e.type] = (counts[e.type] || 0) + 1;
    };
    arg.types.forEach(function (t) { window.addEventListener(t, listener, true); });
    probe = { counts: counts, stop: function () { arg.types.forEach(function (t) { window.removeEventListener(t, listener, true); }); } };
    return {};
  }
  function stopProbe() {
    if (!probe) return { lost: true };
    probe.stop();
    var counts = probe.counts;
    probe = null;
    return { received: counts };
  }

  // element operations --------------------------------------------------------

  function target(arg) {
    var el = refs.get(arg.ref);
    if (!el || !el.isConnected) throw fail('not_found', 'ref ' + arg.ref + ' is stale: take a new nui.snapshot');
    return el;
  }
  function focus(arg) {
    var el = target(arg);
    el.focus({ preventScroll: true });
    if (arg.select) {
      if (typeof el.select === 'function') el.select();
      else if (el.isContentEditable) document.getSelection().selectAllChildren(el);
    }
    return { focused: el.getRootNode().activeElement === el };
  }
  function readValue(arg) {
    var el = target(arg);
    var secret = el.tagName === 'INPUT' && el.type === 'password';
    var value = 'value' in el && el.tagName !== 'LI' ? el.value : el.textContent;
    return { value: secret ? '' : String(value), secret: secret, length: String(value).length };
  }
  function setValue(el, value) {
    var proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : el.tagName === 'SELECT' ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    var desc = Object.getOwnPropertyDescriptor(proto, 'value');
    desc.set.call(el, value);
  }
  function fire(el, type, init) {
    el.dispatchEvent(new Event(type, Object.assign({ bubbles: true, cancelable: true }, init)));
  }
  function selectOption(arg) {
    var el = target(arg);
    if (el.tagName !== 'SELECT') throw fail('invalid_argument', 'the element is a ' + el.tagName.toLowerCase() + ', not a <select>; click it and click its option instead');
    var want = String(arg.option).trim();
    var options = Array.prototype.slice.call(el.options);
    var hits = options.filter(function (o) { return o.value === want; });
    if (!hits.length) hits = options.filter(function (o) { return o.text.trim() === want; });
    if (hits.length !== 1) {
      throw fail(hits.length ? 'invalid_argument' : 'not_found', (hits.length ? 'several options match ' : 'no option matches ') + JSON.stringify(want) + '; options: ' + options.slice(0, 20).map(function (o) { return JSON.stringify(o.text.trim()); }).join(', '));
    }
    el.focus({ preventScroll: true });
    el.selectedIndex = hits[0].index;
    fire(el, 'input');
    fire(el, 'change');
    return { value: hits[0].value, label: hits[0].text.trim(), confirmed: el.selectedIndex === hits[0].index };
  }

  function mouse(el, type, x, y, extra) {
    var init = Object.assign({ bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, button: 0, buttons: 0 }, extra);
    var ctor = type.indexOf('pointer') === 0 ? PointerEvent : MouseEvent;
    if (ctor === PointerEvent) Object.assign(init, { pointerId: 1, pointerType: 'mouse', isPrimary: true });
    el.dispatchEvent(new ctor(type, init));
  }
  function scroller(el) {
    for (var n = el; n && n !== document.documentElement; n = parentOf(n)) {
      var cs = getComputedStyle(n);
      if (/(auto|scroll)/.test(cs.overflowY + cs.overflowX) && (n.scrollHeight > n.clientHeight || n.scrollWidth > n.clientWidth)) return n;
    }
    return document.scrollingElement || document.documentElement;
  }
  function synthetic(arg) {
    var el = arg.ref ? target(arg) : document.activeElement || document.body;
    var x = arg.x, y = arg.y, button = arg.button || 0, buttons = button === 0 ? 1 : button === 2 ? 2 : 4;
    switch (arg.kind) {
      case 'click':
        mouse(el, 'pointerover', x, y); mouse(el, 'mouseover', x, y);
        mouse(el, 'pointerdown', x, y, { button: button, buttons: buttons }); mouse(el, 'mousedown', x, y, { button: button, buttons: buttons });
        if (typeof el.focus === 'function') el.focus({ preventScroll: true });
        mouse(el, 'pointerup', x, y, { button: button }); mouse(el, 'mouseup', x, y, { button: button });
        for (var i = 1; i <= (arg.clickCount || 1); i++) {
          mouse(el, button === 2 ? 'contextmenu' : 'click', x, y, { button: button, detail: i });
          if (i === 2 && button === 0) mouse(el, 'dblclick', x, y, { detail: 2 });
        }
        return {};
      case 'hover':
        ['pointerover', 'pointerenter', 'mouseover', 'mouseenter', 'pointermove', 'mousemove'].forEach(function (t) { mouse(el, t, x, y); });
        return {};
      case 'fill':
        el.focus({ preventScroll: true });
        if (el.isContentEditable) el.textContent = arg.value;
        else setValue(el, arg.value);
        el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: arg.value }));
        fire(el, 'change');
        return {};
      case 'press':
        var init = { key: arg.key, code: arg.code, ctrlKey: !!arg.ctrl, shiftKey: !!arg.shift, altKey: !!arg.alt, metaKey: !!arg.meta, bubbles: true, cancelable: true, composed: true };
        el.dispatchEvent(new KeyboardEvent('keydown', init));
        if (arg.key.length === 1) el.dispatchEvent(new KeyboardEvent('keypress', init));
        el.dispatchEvent(new KeyboardEvent('keyup', init));
        return {};
      case 'scroll':
        var box = scroller(el), before = { x: box.scrollLeft, y: box.scrollTop };
        box.scrollBy({ left: arg.dx, top: arg.dy, behavior: 'instant' });
        return { scroller: describe(box), before: before, after: { x: box.scrollLeft, y: box.scrollTop } };
      case 'drag':
        var src = el, dst = deepPoint(arg.toX, arg.toY) || document.body, steps = 6;
        var dt = new DataTransfer();
        mouse(src, 'pointerdown', x, y, { buttons: 1 }); mouse(src, 'mousedown', x, y, { buttons: 1 });
        if (src.draggable) src.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, clientX: x, clientY: y, dataTransfer: dt }));
        for (var s = 1; s <= steps; s++) {
          var px = x + (arg.toX - x) * s / steps, py = y + (arg.toY - y) * s / steps;
          mouse(src, 'pointermove', px, py, { buttons: 1 }); mouse(src, 'mousemove', px, py, { buttons: 1 });
          if (src.draggable) dst.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, clientX: px, clientY: py, dataTransfer: dt }));
        }
        if (src.draggable) { dst.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, clientX: arg.toX, clientY: arg.toY, dataTransfer: dt })); src.dispatchEvent(new DragEvent('dragend', { bubbles: true, clientX: arg.toX, clientY: arg.toY, dataTransfer: dt })); }
        mouse(dst, 'pointerup', arg.toX, arg.toY); mouse(dst, 'mouseup', arg.toX, arg.toY);
        return {};
    }
    throw fail('invalid_argument', 'unknown synthetic action ' + arg.kind);
  }
  function scrollState(arg) {
    var box = scroller(arg.ref ? target(arg) : document.body);
    return { scroller: describe(box), x: box.scrollLeft, y: box.scrollTop, maxX: box.scrollWidth - box.clientWidth, maxY: box.scrollHeight - box.clientHeight };
  }

  function styles(arg) {
    var el = target(arg), cs = getComputedStyle(el), out = {};
    (arg.properties && arg.properties.length ? arg.properties : STYLES).forEach(function (p) { out[p] = cs.getPropertyValue(p); });
    var info = inspect(el, false), clipped = null;
    var r = el.getBoundingClientRect();
    for (var n = parentOf(el); n && n !== document.documentElement; n = parentOf(n)) {
      var pc = getComputedStyle(n);
      if (pc.overflowX === 'visible' && pc.overflowY === 'visible') continue;
      var p = n.getBoundingClientRect();
      if (r.left < p.left || r.top < p.top || r.right > p.right || r.bottom > p.bottom) { clipped = { by: describe(n), overflow: pc.overflowX + ' ' + pc.overflowY, ref: refOf(n) }; break; }
    }
    return { element: info, styles: out, clippedBy: clipped, parent: describe(parentOf(el)), children: el.children.length, scroll: { x: el.scrollLeft, y: el.scrollTop, w: el.scrollWidth, h: el.scrollHeight } };
  }

  function frameInfo() {
    var scanned = 0, shown = false;
    var all = document.body ? document.body.getElementsByTagName('*') : [];
    for (var i = 0; i < all.length && i < 3000 && !shown; i++, scanned++) {
      var el = all[i];
      if (!visible(el)) continue;
      var cs = getComputedStyle(el);
      shown = /^(IMG|CANVAS|VIDEO|SVG|INPUT|BUTTON|SELECT|TEXTAREA)$/i.test(el.tagName) || !!ownText(el) || cs.backgroundImage !== 'none' || !/rgba\(\d+, \d+, \d+, 0\)|transparent/.test(cs.backgroundColor);
    }
    var count = document.getElementsByTagName('*').length, depth = 0;
    for (var d = document.body ? document.body.getElementsByTagName('*') : [], j = 0; j < d.length && j < 20000; j++) {
      var level = 0;
      for (var n = d[j]; n && n !== document.documentElement; n = n.parentElement) level++;
      if (level > depth) depth = level;
    }
    return { url: location.href, title: document.title, hasFocus: document.hasFocus(), contentVisible: shown, elements: count, maxDepth: depth, viewport: { w: innerWidth, h: innerHeight, scrollX: scrollX, scrollY: scrollY } };
  }

  var methods = { find: find, snapshot: snapshot, startProbe: startProbe, stopProbe: stopProbe, focus: focus, readValue: readValue, selectOption: selectOption, synthetic: synthetic, scrollState: scrollState, styles: styles, frameInfo: frameInfo };
  Object.defineProperty(globalThis, '__lugoNui', {
    enumerable: false,
    value: {
      call: function (name, arg) {
        try { return { result: methods[name](arg || {}) }; }
        catch (e) { return { error: { code: e.code || 'failed', message: String((e && e.message) || e) } }; }
      }
    }
  });
})();
