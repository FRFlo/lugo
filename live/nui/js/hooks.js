// Recorder injected in the page's main world before any page script runs. It
// reports through the __lugoNuiReport binding added by Runtime.addBinding, and
// keeps long tasks for nui.performance. Idempotent: it is also evaluated in
// frames that already exist.
(function () {
  if (window.__lugoHook) return;
  var LIMIT = 8000;
  var tasks = [];
  var resource = '';

  function report(rec) {
    try {
      if (typeof window.__lugoNuiReport === 'function') window.__lugoNuiReport(JSON.stringify(rec));
    } catch (e) {}
  }
  function encode(value) {
    try {
      var s = JSON.stringify(value);
      return s === undefined ? 'null' : s;
    } catch (e) {
      return JSON.stringify(String(value));
    }
  }
  function cut(text) {
    text = text == null ? '' : String(text);
    return text.length > LIMIT ? text.slice(0, LIMIT) : text;
  }
  function bodyText(body) {
    if (body == null) return '';
    if (typeof body === 'string') return cut(body);
    return '[' + Object.prototype.toString.call(body).slice(8, -1) + ']';
  }
  function parentResource() {
    try {
      if (typeof window.GetParentResourceName === 'function') resource = String(window.GetParentResourceName());
    } catch (e) {}
    return resource.toLowerCase();
  }
  // NUI callbacks are requests to https://<resource>/<callback>.
  function callbackName(url) {
    var u;
    try { u = new URL(url, location.href); } catch (e) { return null; }
    var own = parentResource();
    var host = u.host.toLowerCase();
    if (own ? host !== own : (host.indexOf('.') >= 0 || host === 'localhost')) return null;
    return decodeURIComponent(u.pathname.replace(/^\//, ''));
  }
  function callback(url, method, started, request) {
    var name = callbackName(url);
    if (name === null) return null;
    return { t: 'callback', name: name, method: method, request: bodyText(request), started: started };
  }
  function finish(rec) {
    rec.durationMs = Math.round(performance.now() - rec.started);
    delete rec.started;
    report(rec);
  }

  window.addEventListener('message', function (event) {
    var json = encode(event.data);
    report({ t: 'message', origin: event.origin, size: json.length, json: json.length <= LIMIT ? json : '', preview: json.length <= LIMIT ? '' : json.slice(0, 300) });
  }, true);

  var nativeFetch = window.fetch;
  if (typeof nativeFetch === 'function') {
    window.fetch = function (input, init) {
      var rec = null;
      try {
        var url = typeof input === 'string' ? input : (input && input.url) || String(input);
        var method = (init && init.method) || (input && input.method) || 'GET';
        rec = callback(url, String(method).toUpperCase(), performance.now(), init && init.body);
      } catch (e) {}
      var promise = nativeFetch.apply(this, arguments);
      if (!rec) return promise;
      promise.then(function (response) {
        rec.status = response.status;
        response.clone().text().then(function (text) { rec.response = cut(text); finish(rec); }, function () { finish(rec); });
      }, function (error) {
        rec.error = String((error && error.message) || error);
        finish(rec);
      });
      return promise;
    };
  }

  var proto = window.XMLHttpRequest && XMLHttpRequest.prototype;
  if (proto) {
    var nativeOpen = proto.open;
    var nativeSend = proto.send;
    proto.open = function (method, url) {
      this.__lugoCall = { method: String(method).toUpperCase(), url: String(url) };
      return nativeOpen.apply(this, arguments);
    };
    proto.send = function (body) {
      var call = this.__lugoCall;
      var rec = call && callback(call.url, call.method, performance.now(), body);
      if (rec) {
        this.addEventListener('loadend', function () {
          rec.status = this.status;
          if (this.status === 0) rec.error = 'request failed';
          try { rec.response = cut(this.responseType === '' || this.responseType === 'text' ? this.responseText : ''); } catch (e) {}
          finish(rec);
        });
      }
      return nativeSend.apply(this, arguments);
    };
  }

  try {
    new PerformanceObserver(function (list) {
      list.getEntries().forEach(function (entry) {
        tasks.push({ start: Math.round(entry.startTime), durationMs: Math.round(entry.duration) });
        if (tasks.length > 100) tasks.shift();
      });
    }).observe({ entryTypes: ['longtask'] });
  } catch (e) {}

  Object.defineProperty(window, '__lugoHook', { value: { tasks: tasks }, enumerable: false });
})();
