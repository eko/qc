/* qc report: progressive enhancement of a static page.
   Charts are re-rendered from their embedded data at the page's pixel size,
   with a tooltip reading the measured values, legend toggles and a linked
   zoom on time. Tables sort, commands copy. Nothing here fetches anything. */
(function () {
  'use strict';

  var doc = document;
  var root = doc.documentElement;
  var SVGNS = 'http://www.w3.org/2000/svg';
  root.classList.add('js');

  var reduceMotion = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  /* ---------- formatting (mirrors svg.go) ---------- */

  function pad(n, w) {
    n = String(n);
    while (n.length < w) n = '0' + n;
    return n;
  }

  // clockMs is hh:mm:ss.mmm, the exact position of a frame.
  function clockMs(s) {
    var ms = Math.round(Math.max(s, 0) * 1000);
    return pad(Math.floor(ms / 3600000), 2) + ':' + pad(Math.floor(ms / 60000) % 60, 2) + ':' +
      pad(Math.floor(ms / 1000) % 60, 2) + '.' + pad(ms % 1000, 3);
  }

  function timeLabel(s, digits) {
    return clockLabel(s, digits, false);
  }

  function clockLabel(s, digits, hours) {
    var scale = Math.pow(10, digits);
    var total = Math.round(Math.max(s, 0) * scale);
    var whole = Math.floor(total / scale);
    var h = Math.floor(whole / 3600), m = Math.floor(whole / 60) % 60;
    var sec = pad(whole % 60, 2);
    if (digits > 0) sec += '.' + pad(total - whole * scale, digits);
    return h > 0 || hours ? h + ':' + pad(m, 2) + ':' + sec : m + ':' + sec;
  }

  function trim(v) {
    return String(Math.round(v * 100) / 100);
  }

  function bitrateLabel(v) {
    if (v >= 1e6) return (v / 1e6).toFixed(2) + ' Mb/s';
    if (v >= 1e3) return (v / 1e3).toFixed(0) + ' kb/s';
    return v.toFixed(0) + ' b/s';
  }

  function bitrateTick(v) {
    if (v >= 1e6) return trim(v / 1e6) + ' Mb/s';
    if (v >= 1e3) return trim(v / 1e3) + ' kb/s';
    return trim(v) + ' b/s';
  }

  function bytesLabel(v) {
    if (v >= 1048576) return (v / 1048576).toFixed(1) + ' MiB';
    if (v < 1024) return v.toFixed(0) + ' B';
    return (v / 1024).toFixed(1) + ' KiB';
  }

  function bytesTick(v) {
    if (v >= 1048576) return trim(v / 1048576) + ' MiB';
    if (v >= 1024) return trim(v / 1024) + ' KiB';
    return trim(v) + ' B';
  }

  function stepDigits(step) {
    if (step <= 0 || step >= 1) return 0;
    return Math.min(3, Math.ceil(-Math.log10(step) - 1e-9));
  }

  function tickLabel(unit, v, step) {
    switch (unit) {
      case 'time': return timeLabel(v, stepDigits(step));
      case 'bitrate': return bitrateTick(v);
      case 'bytes': return bytesTick(v);
    }
    return String(Math.round(v * 1000) / 1000);
  }

  function valueLabel(unit, v, digits) {
    switch (unit) {
      case 'time': return clockMs(v);
      case 'bitrate': return bitrateLabel(v);
      case 'bytes': return bytesLabel(v);
    }
    return v.toFixed(digits);
  }

  /* ---------- ticks (mirrors svg.go) ---------- */

  var TIME_STEPS = [0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5,
    1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600];

  function niceStep(span, n) {
    var raw = span / n;
    var mag = Math.pow(10, Math.floor(Math.log10(raw)));
    var ms = [1, 2, 2.5, 5];
    for (var i = 0; i < ms.length; i++) if (raw <= ms[i] * mag) return ms[i] * mag;
    return 10 * mag;
  }

  function unitStep(unit, span, n) {
    if (unit === 'bytes') {
      var units = [1048576, 1024];
      for (var i = 0; i < units.length; i++) {
        if (span >= units[i] * n) return niceStep(span / units[i], n) * units[i];
      }
    }
    return niceStep(span, n);
  }

  function timeStep(span, n) {
    var raw = span / n;
    for (var i = 0; i < TIME_STEPS.length; i++) if (raw <= TIME_STEPS[i]) return TIME_STEPS[i];
    return TIME_STEPS[TIME_STEPS.length - 1];
  }

  function linearTicks(lo, hi, step) {
    var out = [];
    for (var k = Math.ceil(lo / step - 1e-9); k * step <= hi + 1e-9 * step; k++) out.push(k * step);
    return out;
  }

  function logTicks(lo, hi) {
    var all = [], wide = [];
    for (var d = Math.floor(Math.log10(lo)); d <= Math.ceil(Math.log10(hi)); d++) {
      [1, 2, 5].forEach(function (m) {
        var v = m * Math.pow(10, d);
        if (v >= lo * (1 - 1e-9) && v <= hi * (1 + 1e-9)) {
          all.push(v);
          if (m !== 2) wide.push(v);
        }
      });
    }
    if (all.length < 2) return [lo, hi];
    return all.length > 9 ? wide : all;
  }

  /* ---------- data ---------- */

  // column decodes svg.go's compact columns: a progression or quantized
  // integer deltas.
  function column(c) {
    var n = c.n || 0, out = new Float64Array(n), i;
    if (c.d) {
      var acc = 0, q = c.q || 1;
      for (i = 0; i < n; i++) {
        acc += c.d[i];
        out[i] = acc / q;
      }
    } else {
      var a = c.a || 0, s = c.s || 0;
      for (i = 0; i < n; i++) out[i] = a + i * s;
    }
    return out;
  }

  // lowerBound is the first index whose value is >= v.
  function lowerBound(xs, v) {
    var lo = 0, hi = xs.length;
    while (lo < hi) {
      var mid = (lo + hi) >> 1;
      if (xs[mid] < v) lo = mid + 1; else hi = mid;
    }
    return lo;
  }

  function nearestIndex(s, v) {
    var xs = s.x, n = xs.length;
    if (!n) return -1;
    var i = lowerBound(xs, v);
    if (s.style === 'step') {
      if (i < n && xs[i] === v) return i;
      return i - 1;
    }
    if (i >= n) return n - 1;
    if (i > 0 && v - xs[i - 1] <= xs[i] - v) return i - 1;
    return i;
  }

  /* ---------- DOM helpers ---------- */

  function svgEl(tag, attrs, parent) {
    var e = doc.createElementNS(SVGNS, tag);
    for (var k in attrs) if (Object.prototype.hasOwnProperty.call(attrs, k)) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  }

  function htmlEl(tag, cls, text, parent) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  }

  function r1(v) {
    return Math.round(v * 10) / 10;
  }

  var toastTimer;
  function toast(msg) {
    var t = doc.querySelector('.toast');
    if (!t) return;
    t.textContent = msg;
    t.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.classList.remove('show'); }, 1600);
  }

  /* ---------- charts ---------- */

  var PAD_TOP = 10, PAD_RIGHT = 16, PAD_BOTTOM = 28, Y_TICKS = 4, EDGE = 28;
  var charts = [];
  var clipCount = 0;

  // readData parses a chart's data, inflating it when the report gzipped
  // it (long titles).
  function readData(fig) {
    var el = fig.querySelector('.chart-data');
    if (!el) return Promise.reject(new Error('no chart data'));
    if (el.getAttribute('data-encoding') !== 'gzip') {
      return Promise.resolve().then(function () { return JSON.parse(el.textContent); });
    }
    if (!('DecompressionStream' in window)) return Promise.reject(new Error('DecompressionStream unsupported'));
    var bin = atob(el.textContent.trim()), bytes = new Uint8Array(bin.length);
    for (var i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    var stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream('gzip'));
    return new Response(stream).text().then(JSON.parse);
  }

  function Chart(fig, d) {
    this.fig = fig;
    this.d = d;
    this.point = fig.getAttribute('data-mode') === 'point';
    this.plotEl = fig.querySelector('.plot');
    this.svg = fig.querySelector('svg');
    this.log = !!d.log;
    this.full = [d.xr[0], d.xr[1]];
    this.view = this.full.slice();
    this.hidden = {};
    this.cursor = null;
    this.mark = null;
    this.clip = 'qc-clip-' + (++clipCount);
    this.series = (d.series || []).map(function (s) {
      var out = { i: s.i, name: s.n, key: s.k, color: s.c, style: s.s, bold: !!s.b, notip: !!s.notip, tiponly: !!s.tiponly, digits: s.d || 0 };
      out.x = column(s.x);
      out.y = column(s.y);
      out.f = s.f ? column(s.f) : null;
      out.info = s.info || null;
      return out;
    });
    this.guides = this.series.filter(function (s) { return s.style === 'guide'; });
    this.tipSeries = this.series.filter(function (s) { return !s.notip && s.x.length; });
    this.primary = this.tipSeries.filter(function (s) { return !s.tiponly && s.style !== 'step'; })[0] || this.tipSeries[0] || null;
    this.build();
    this.render();
  }

  Chart.prototype.sx = function (v) {
    return this.log ? Math.log(Math.max(v, 1e-9)) : v;
  };

  Chart.prototype.ux = function (v) {
    return this.log ? Math.exp(v) : v;
  };

  Chart.prototype.isTime = function () {
    return !this.point && this.d.x === 'time';
  };

  Chart.prototype.zoomed = function () {
    return this.view[0] > this.full[0] + 1e-9 || this.view[1] < this.full[1] - 1e-9;
  };

  Chart.prototype.build = function () {
    var self = this, fig = this.fig;
    var head = fig.querySelector('.chart-head');
    if (!head) {
      head = htmlEl('div', 'chart-head');
      fig.insertBefore(head, this.plotEl);
    }

    fig.querySelectorAll('.key').forEach(function (key) {
      key.addEventListener('click', function () {
        var k = key.getAttribute('data-key');
        self.hidden[k] = !self.hidden[k];
        key.setAttribute('aria-pressed', self.hidden[k] ? 'false' : 'true');
        self.render();
        self.refreshTip();
      });
    });

    if (!this.point) {
      var tools = htmlEl('div', 'chart-tools', null, head);
      this.zoomLabel = htmlEl('span', 'zoom-label', '', tools);
      var mk = function (text, label, fn) {
        var b = htmlEl('button', null, text, tools);
        b.type = 'button';
        b.title = label;
        b.setAttribute('aria-label', label);
        b.addEventListener('click', fn);
        return b;
      };
      mk('−', 'Zoom out', function () { self.zoomBy(2); });
      mk('+', 'Zoom in', function () { self.zoomBy(0.5); });
      this.resetBtn = mk('Reset', 'Reset zoom', function () { self.reset(); });
    }

    this.tip = htmlEl('div', 'tip', null, this.plotEl);
    this.tip.hidden = true;
    this.tip.id = this.clip + '-tip';
    this.plotEl.setAttribute('tabindex', '0');
    this.plotEl.setAttribute('data-interactive', '');
    this.plotEl.setAttribute('aria-describedby', this.tip.id);
    this.plotEl.setAttribute('aria-label', (this.svg.getAttribute('aria-label') || 'Chart') +
      (this.point ? '. Arrow keys step through the points.' : '. Arrow keys read values, plus and minus zoom, Escape resets.'));

    this.plotEl.addEventListener('pointermove', function (e) { self.onMove(e); });
    this.plotEl.addEventListener('pointerdown', function (e) { self.onDown(e); });
    this.plotEl.addEventListener('pointerup', function (e) { self.onUp(e); });
    this.plotEl.addEventListener('pointercancel', function () { self.brush = null; self.drawBrush(); });
    this.plotEl.addEventListener('pointerleave', function (e) {
      if (e.pointerType === 'mouse' && !self.brush) self.hideTip();
    });
    this.plotEl.addEventListener('dblclick', function (e) {
      e.preventDefault();
      self.reset();
    });
    this.plotEl.addEventListener('keydown', function (e) { self.onKey(e); });
    this.plotEl.addEventListener('blur', function () { self.hideTip(); });
  };

  // layout sizes the chart to its container: one SVG unit per CSS pixel,
  // so labels keep their size on phones.
  Chart.prototype.layout = function () {
    var w = Math.max(280, Math.round(this.plotEl.clientWidth || this.d.w));
    var h = this.d.h;
    if (w < 560) h = Math.round(h * 0.85);
    var yLo = this.d.yr[0], yHi = this.d.yr[1], step = this.d.ys || (yHi - yLo) / Y_TICKS;
    var logy = !!this.d.logy;
    var ticks = logy ? logTicks(yLo, yHi) : linearTicks(yLo, yHi, step);
    var unit = this.d.y, longest = 0;
    var labels = ticks.map(function (v) {
      var l = tickLabel(unit, v, logy ? v : step);
      longest = Math.max(longest, l.length);
      return l;
    });
    var left = Math.max(36, Math.round(longest * 6.4 + 14));
    this.box = { l: left, t: PAD_TOP, r: w - PAD_RIGHT, b: h - PAD_BOTTOM, w: w, h: h };
    this.yTicks = ticks;
    this.yLabels = labels;
  };

  Chart.prototype.X = function (v) {
    var b = this.box;
    return b.l + (this.sx(v) - this.view[0]) / (this.view[1] - this.view[0]) * (b.r - b.l);
  };

  Chart.prototype.Y = function (v) {
    var b = this.box, lo = this.d.yr[0], hi = this.d.yr[1];
    v = Math.max(Math.min(v, hi), lo);
    if (this.d.logy) return b.t + Math.log(hi / v) / Math.log(hi / lo) * (b.b - b.t);
    return b.t + (hi - v) / (hi - lo) * (b.b - b.t);
  };

  // dataX is the unscaled x under a plot x.
  Chart.prototype.dataX = function (px) {
    var b = this.box;
    return this.ux(this.view[0] + (px - b.l) / (b.r - b.l) * (this.view[1] - this.view[0]));
  };

  Chart.prototype.render = function () {
    this.layout();
    var self = this, b = this.box, svg = this.svg;
    while (svg.firstChild) svg.removeChild(svg.firstChild);
    svg.setAttribute('viewBox', '0 0 ' + b.w + ' ' + b.h);

    var defs = svgEl('defs', {}, svg);
    var cp = svgEl('clipPath', { id: this.clip }, defs);
    svgEl('rect', { x: b.l, y: b.t - 6, width: b.r - b.l, height: b.b - b.t + 12 }, cp);

    // Area series fade downwards: one gradient per colour.
    this.grads = {};
    this.series.forEach(function (s, i) {
      if (s.style !== 'area' || self.grads[s.color]) return;
      var id = self.clip + '-g' + i;
      var lg = svgEl('linearGradient', { id: id, x1: 0, y1: 0, x2: 0, y2: 1 }, defs);
      svgEl('stop', { offset: '0', style: 'stop-color:' + s.color + ';stop-opacity:0.32' }, lg);
      svgEl('stop', { offset: '1', style: 'stop-color:' + s.color + ';stop-opacity:0.02' }, lg);
      self.grads[s.color] = id;
    });

    var gy = svgEl('g', { 'class': 'yaxis' }, svg);
    this.yTicks.forEach(function (v, i) {
      var y = r1(self.Y(v));
      svgEl('line', { x1: b.l, x2: b.r, y1: y, y2: y, 'class': 'grid' }, gy);
      svgEl('text', { x: b.l - 8, y: y + 4, 'class': 'axis', 'text-anchor': 'end' }, gy).textContent = self.yLabels[i];
    });
    svgEl('line', { x1: b.l, x2: b.r, y1: b.b, y2: b.b, 'class': 'baseline' }, gy);

    var gz = svgEl('g', { 'class': 'zones' }, svg);
    (this.d.zones || []).forEach(function (z) {
      var top = self.Y(Math.max(z.a, z.b)), bottom = self.Y(Math.min(z.a, z.b));
      svgEl('rect', { x: b.l, y: r1(top), width: b.r - b.l, height: r1(Math.max(bottom - top, 1)), 'class': 'zone', style: 'fill:' + z.c }, gz);
      svgEl('text', { x: b.l + 6, y: r1(bottom + 11), 'class': 'zone-label' }, gz).textContent = z.l;
    });

    var gb = svgEl('g', { 'class': 'bands', 'clip-path': 'url(#' + this.clip + ')' }, svg);
    (this.d.bands || []).forEach(function (band) {
      if (band.b < self.ux(self.view[0]) || band.a > self.ux(self.view[1])) return;
      var x0 = self.X(band.a), x1 = self.X(band.b);
      svgEl('rect', { x: r1(x0), y: b.t, width: r1(Math.max(x1 - x0, 1)), height: b.b - b.t, 'class': 'band', style: 'fill:' + band.c }, gb);
    });

    this.drawXAxis(svg);

    var gs = svgEl('g', { 'clip-path': 'url(#' + this.clip + ')' }, svg);
    this.series.forEach(function (s) {
      if (s.tiponly) return;
      var g = svgEl('g', { 'class': 'series' + (self.hidden[s.key] ? ' off' : '') }, gs);
      self.drawSeries(g, s);
    });

    this.drawGuideLabels(svg);
    this.overlay = svgEl('g', { 'class': 'overlay' }, svg);
    this.drawMark();

    if (this.resetBtn) {
      this.resetBtn.disabled = !this.zoomed();
      this.zoomLabel.textContent = this.zoomed() && this.isTime()
        ? timeLabel(this.view[0], 1) + ' – ' + timeLabel(this.view[1], 1) : '';
    }
  };

  Chart.prototype.drawXAxis = function (svg) {
    var self = this, b = this.box, g = svgEl('g', { 'class': 'xaxis' }, svg);
    var lo = this.view[0], hi = this.view[1], ticks, step;
    var target = Math.max(2, Math.min(6, Math.floor((b.r - b.l) / 80)));

    if (this.log) {
      ticks = logTicks(Math.exp(lo), Math.exp(hi));
      step = 0;
    } else {
      step = this.d.x === 'time' ? timeStep(hi - lo, target) : niceStep(hi - lo, target);
      ticks = linearTicks(lo, hi, step);
    }

    var last = -Infinity;
    ticks.forEach(function (v) {
      var x = r1(self.X(v));
      // On a narrow log axis the ticks come closer than their labels.
      if (self.log && x - last < 58) return;
      last = x;
      var anchor = x - b.l < EDGE ? 'start' : b.r - x < EDGE ? 'end' : 'middle';
      svgEl('line', { x1: x, x2: x, y1: b.b, y2: b.b + 4, 'class': 'tick' }, g);
      var label = tickLabel(self.d.x, v, step || v);
      // Every label of an axis reaching an hour shows hours.
      if (self.d.x === 'time' && hi >= 3600) label = clockLabel(v, stepDigits(step), true);
      svgEl('text', { x: x, y: b.h - 8, 'class': 'axis', 'text-anchor': anchor }, g).textContent = label;
    });
  };

  // visible is the index range of a series' samples in view, with one
  // neighbour on each side so lines reach the plot edges.
  Chart.prototype.visible = function (s) {
    var lo = this.ux(this.view[0]), hi = this.ux(this.view[1]);
    var i0 = Math.max(0, lowerBound(s.x, lo) - 1);
    var i1 = Math.min(s.x.length, lowerBound(s.x, hi) + 2);
    if (i1 < s.x.length && s.x[i1 - 1] <= hi) i1++;
    return [i0, Math.min(i1, s.x.length)];
  };

  Chart.prototype.drawSeries = function (g, s) {
    var self = this, b = this.box, range = this.visible(s), i0 = range[0], i1 = range[1], n = i1 - i0;
    if (n <= 0) return;
    var budget = Math.max(50, Math.round(b.r - b.l));
    var i, j;

    if (s.style === 'markers') {
      var count = Math.min(n, Math.round(budget / 2));
      for (j = 0; j < count; j++) {
        i = i0 + Math.floor(j * n / count);
        svgEl('circle', { cx: r1(self.X(s.x[i])), cy: r1(self.Y(s.y[i])), r: 4, 'class': 'dot', style: 'fill:' + s.color }, g);
      }
      return;
    }

    var mean = [], lows = [], highs = [];
    if (n > budget && s.style !== 'step') {
      for (j = 0; j < budget; j++) {
        var from = i0 + Math.floor(j * n / budget), to = i0 + Math.floor((j + 1) * n / budget);
        var sx = 0, sy = 0, mn = Infinity, mx = -Infinity;
        for (i = from; i < to; i++) {
          sx += s.x[i];
          sy += s.y[i];
          if (s.y[i] < mn) mn = s.y[i];
          if (s.y[i] > mx) mx = s.y[i];
        }
        var cx = self.X(sx / (to - from));
        mean.push([cx, self.Y(sy / (to - from))]);
        lows.push([cx, self.Y(mn)]);
        highs.push([cx, self.Y(mx)]);
      }
    } else {
      for (i = i0; i < i1; i++) mean.push([self.X(s.x[i]), self.Y(s.y[i])]);
    }

    var path = function (pts) {
      return pts.map(function (p, k) { return (k ? 'L' : 'M') + r1(p[0]) + ',' + r1(p[1]); }).join(' ');
    };

    if (s.style === 'area') {
      var grad = this.grads[s.color];
      svgEl('path', {
        d: path(mean) + ' L' + r1(mean[mean.length - 1][0]) + ',' + b.b + ' L' + r1(mean[0][0]) + ',' + b.b + ' Z',
        'class': grad ? 'area grad' : 'area', style: 'fill:' + (grad ? 'url(#' + grad + ')' : s.color)
      }, g);
    } else if (highs.length) {
      svgEl('path', { d: path(highs) + ' ' + path(lows.slice().reverse()).replace('M', 'L') + ' Z', 'class': 'envelope', style: 'fill:' + s.color }, g);
    }

    var cls = s.style === 'guide' ? 'line guide' : s.bold ? 'line bold' : 'line';
    svgEl('path', { d: path(mean), 'class': cls, style: 'stroke:' + s.color }, g);
  };

  // drawGuideLabels names the reference lines at the right edge, pushed
  // apart when close.
  Chart.prototype.drawGuideLabels = function (svg) {
    var self = this, b = this.box;
    var list = this.guides.filter(function (s) { return s.y.length && !self.hidden[s.key]; }).map(function (s) {
      return { y: Math.max(self.Y(s.y[0]) - 5, b.t + 10), s: s };
    }).sort(function (a, c) { return a.y - c.y; });
    if (!list.length) return;
    var g = svgEl('g', { 'class': 'guides' }, svg);
    list.forEach(function (l, i) {
      if (i > 0 && l.y - list[i - 1].y < 12) l.y = list[i - 1].y + 12;
      svgEl('text', { x: b.r - 4, y: r1(l.y), 'text-anchor': 'end', 'class': 'guide-label', style: 'fill:' + l.s.color }, g).textContent = l.s.name;
    });
  };

  Chart.prototype.drawMark = function () {
    if (!this.mark || !this.overlay) return;
    var b = this.box, x0 = this.X(this.mark[0]), x1 = this.X(this.mark[1]);
    if (x1 < b.l || x0 > b.r) return;
    x0 = Math.max(x0, b.l);
    x1 = Math.min(x1, b.r);
    var g = svgEl('g', {}, this.overlay);
    svgEl('rect', { x: r1(x0), y: b.t, width: r1(Math.max(x1 - x0, 2)), height: b.b - b.t, 'class': 'mark' }, g);
    svgEl('line', { x1: r1(x0), x2: r1(x0), y1: b.t, y2: b.b, 'class': 'mark-edge' }, g);
    if (x1 - x0 > 2) svgEl('line', { x1: r1(x1), x2: r1(x1), y1: b.t, y2: b.b, 'class': 'mark-edge' }, g);
  };

  /* ----- pointer & keyboard ----- */

  Chart.prototype.local = function (e) {
    var rect = this.svg.getBoundingClientRect();
    return { x: (e.clientX - rect.left) * this.box.w / rect.width, y: (e.clientY - rect.top) * this.box.h / rect.height, rect: rect };
  };

  Chart.prototype.onDown = function (e) {
    // A tap reads the values under the finger.
    if (e.pointerType !== 'mouse') this.onMove(e);
    if (this.point || e.button !== 0 || e.pointerType === 'touch') return;
    var p = this.local(e);
    if (p.x < this.box.l || p.x > this.box.r) return;
    this.brush = { from: p.x, to: p.x };
    try { this.plotEl.setPointerCapture(e.pointerId); } catch (err) { /* capture is optional */ }
  };

  Chart.prototype.onUp = function (e) {
    var br = this.brush;
    this.brush = null;
    this.drawBrush();
    if (!br) return;
    try { this.plotEl.releasePointerCapture(e.pointerId); } catch (err) { /* capture is optional */ }
    if (Math.abs(br.to - br.from) < 6) return;
    var a = this.sx(this.dataX(Math.max(Math.min(br.from, br.to), this.box.l)));
    var b = this.sx(this.dataX(Math.min(Math.max(br.from, br.to), this.box.r)));
    this.setView(a, b, true);
  };

  Chart.prototype.onMove = function (e) {
    var p = this.local(e);
    if (this.brush) {
      this.brush.to = Math.max(this.box.l, Math.min(this.box.r, p.x));
      this.drawBrush();
    }
    if (this.point) this.pointAt(p.x, p.y);
    else this.cursorAt(this.dataX(Math.max(this.box.l, Math.min(this.box.r, p.x))), p);
  };

  Chart.prototype.drawBrush = function () {
    var old = this.svg.querySelector('.brush');
    if (old) old.parentNode.removeChild(old);
    if (!this.brush || !this.overlay) return;
    var x0 = Math.min(this.brush.from, this.brush.to), x1 = Math.max(this.brush.from, this.brush.to);
    svgEl('rect', { x: r1(x0), y: this.box.t, width: r1(x1 - x0), height: this.box.b - this.box.t, 'class': 'brush' }, this.overlay);
  };

  Chart.prototype.onKey = function (e) {
    var k = e.key;
    if (this.point) {
      if (k === 'ArrowRight' || k === 'ArrowLeft') {
        this.stepPoint(k === 'ArrowRight' ? 1 : -1);
        e.preventDefault();
      } else if (k === 'Escape') this.hideTip();
      return;
    }
    var s = this.primary;
    if ((k === 'ArrowRight' || k === 'ArrowLeft' || k === 'Home' || k === 'End') && s) {
      var i = this.cursor == null ? lowerBound(s.x, this.ux(this.view[0])) : nearestIndex(s, this.cursor);
      var n = e.shiftKey ? 10 : 1;
      if (k === 'ArrowRight') i += this.cursor == null ? 0 : n;
      if (k === 'ArrowLeft') i -= this.cursor == null ? 0 : n;
      if (k === 'Home') i = lowerBound(s.x, this.ux(this.view[0]));
      if (k === 'End') i = lowerBound(s.x, this.ux(this.view[1])) - 1;
      i = Math.max(0, Math.min(s.x.length - 1, i));
      var t = this.sx(s.x[i]);
      if (t < this.view[0] || t > this.view[1]) {
        var span = this.view[1] - this.view[0];
        this.setView(t - span / 2, t + span / 2, true);
      }
      this.cursorAt(s.x[i], null);
      e.preventDefault();
    } else if (k === '+' || k === '=') {
      this.zoomBy(0.5);
      e.preventDefault();
    } else if (k === '-' || k === '_') {
      this.zoomBy(2);
      e.preventDefault();
    } else if (k === 'Escape' || k === '0') {
      this.hideTip();
      this.reset();
    }
  };

  /* ----- zoom, linked across time charts ----- */

  Chart.prototype.minSpan = function () {
    var s = this.primary;
    if (s && s.x.length > 1) return Math.max(1e-3, 4 * (s.x[s.x.length - 1] - s.x[0]) / (s.x.length - 1));
    return (this.full[1] - this.full[0]) / 1000;
  };

  Chart.prototype.clampView = function (a, b) {
    var lo = this.full[0], hi = this.full[1], min = Math.min(this.minSpan(), hi - lo);
    if (b - a < min) {
      var c = (a + b) / 2;
      a = c - min / 2;
      b = c + min / 2;
    }
    if (a < lo) { b += lo - a; a = lo; }
    if (b > hi) { a -= b - hi; b = hi; }
    return [Math.max(a, lo), Math.min(b, hi)];
  };

  Chart.prototype.setView = function (a, b, linked) {
    if (linked && this.isTime()) {
      timeCharts().forEach(function (c) { c.applyView(a, b); });
      return;
    }
    this.applyView(a, b);
  };

  Chart.prototype.applyView = function (a, b) {
    this.view = this.clampView(a, b);
    if (this.isTime()) monitors.forEach(function (m) { m.showWindow(a, b); });
    this.render();
    this.refreshTip();
  };

  Chart.prototype.zoomBy = function (factor) {
    var c = this.cursor != null ? this.sx(this.cursor) : (this.view[0] + this.view[1]) / 2;
    var a = c - (c - this.view[0]) * factor, b = c + (this.view[1] - c) * factor;
    this.setView(a, b, true);
  };

  Chart.prototype.reset = function () {
    if (this.isTime()) {
      timeCharts().forEach(function (c) { c.mark = null; c.applyView(c.full[0], c.full[1]); });
      return;
    }
    this.applyView(this.full[0], this.full[1]);
  };

  function timeCharts() {
    return charts.filter(function (c) { return c.isTime(); });
  }

  /* ----- tooltips ----- */

  Chart.prototype.hideTip = function () {
    var self = this;
    var had = this.cursor != null;
    this.tip.hidden = true;
    this.cursor = null;
    this.lastPoint = null;
    this.clearHover();
    if (had && this.isTime()) {
      timeCharts().forEach(function (c) { if (c !== self) c.ghostAt(null); });
      monitors.forEach(function (m) { m.readAt(null); });
    }
  };

  // ghostAt echoes another time chart's cursor: the same instant on every
  // time chart of the page, without a tooltip.
  Chart.prototype.ghostAt = function (t) {
    if (!this.overlay) return;
    var old = this.overlay.querySelector('.ghost');
    if (old) old.parentNode.removeChild(old);
    if (t == null || this.cursor != null) return;
    var b = this.box, x = this.X(t);
    if (x < b.l || x > b.r) return;
    svgEl('line', { x1: r1(x), x2: r1(x), y1: b.t, y2: b.b, 'class': 'crosshair ghost' }, this.overlay);
  };

  Chart.prototype.clearHover = function () {
    if (!this.overlay) return;
    this.overlay.querySelectorAll('.hover').forEach(function (n) { n.parentNode.removeChild(n); });
  };

  Chart.prototype.refreshTip = function () {
    if (this.tip.hidden) return;
    if (this.point && this.lastPoint) this.showPoint(this.lastPoint.s, this.lastPoint.i);
    else if (this.cursor != null) this.cursorAt(this.cursor, this.lastPos);
  };

  Chart.prototype.placeTip = function (px, py) {
    var tip = this.tip, rect = this.svg.getBoundingClientRect();
    var scale = rect.width / this.box.w;
    var x = px * scale, y = py * scale;
    tip.hidden = false;
    var tw = tip.offsetWidth, th = tip.offsetHeight, w = this.plotEl.clientWidth;
    var left = x + 16;
    if (left + tw > w) left = x - 16 - tw;
    if (left < 0) left = Math.max(0, Math.min(w - tw, x - tw / 2));
    var top = Math.max(0, Math.min(y - th / 2, rect.height - th));
    tip.style.left = Math.round(left) + 'px';
    tip.style.top = Math.round(top) + 'px';
  };

  // cursorAt shows every series at time t: the crosshair snaps to the
  // nearest sample of the primary series.
  Chart.prototype.cursorAt = function (t, pos) {
    var self = this, s0 = this.primary;
    if (!s0) return;
    var visibleSeries = this.tipSeries.filter(function (s) { return !self.hidden[s.key]; });
    var i0 = nearestIndex(s0, t);
    if (i0 < 0) return;
    var at = self.hidden[s0.key] ? t : s0.x[i0];
    this.cursor = at;
    this.lastPos = pos;
    this.clearHover();

    var b = this.box, cx = this.X(at);
    if (cx < b.l - 1 || cx > b.r + 1) {
      this.tip.hidden = true;
      return;
    }
    svgEl('line', { x1: r1(cx), x2: r1(cx), y1: b.t, y2: b.b, 'class': 'crosshair hover' }, this.overlay);
    if (this.isTime()) {
      timeCharts().forEach(function (c) { if (c !== self) c.ghostAt(at); });
      monitors.forEach(function (m) { m.readAt(at); });
    }

    var tip = this.tip;
    tip.textContent = '';
    var head = htmlEl('div', 'tip-head', null, tip);
    htmlEl('b', null, valueLabel(this.d.x, at, 0), head);
    if (s0.f && !self.hidden[s0.key]) htmlEl('span', null, 'frame ' + Math.round(s0.f[i0]), head);
    // Series whose samples carry details (per-shot rungs) name the sample
    // once in the head and list their own fields on their row.
    var described = visibleSeries.filter(function (s) { return s.info; })[0];
    tip.classList.toggle('wide', !!described);
    if (described) {
      var di = nearestIndex(described, t);
      if (di >= 0 && described.info[di]) htmlEl('span', null, described.info[di].t, head);
    }

    var anchorY = null, separated = false;
    visibleSeries.forEach(function (s) {
      var i = nearestIndex(s, t);
      if (i < 0 || i >= s.x.length) return;
      if (s.tiponly && !separated) {
        separated = true;
        htmlEl('div', 'tip-sep', 'same frame', tip);
      }
      var row = htmlEl('div', 'tip-row', null, tip);
      var key = htmlEl('i', null, null, row);
      key.style.setProperty('--c', s.tiponly ? 'var(--muted)' : s.color);
      htmlEl('b', null, valueLabel(s.tiponly ? 'number' : self.d.y, s.y[i], s.digits), row);
      htmlEl('span', null, s.name, row);
      if (s.style !== 'step' && Math.abs(s.x[i] - at) > 5e-4) {
        var own = s.f ? 'frame ' + Math.round(s.f[i]) + ' at ' + clockMs(s.x[i]) : 'at ' + clockMs(s.x[i]);
        htmlEl('small', null, own, row);
      }
      if (s.info && s.info[i]) {
        htmlEl('small', null, (s.info[i].r || []).map(function (f) { return f[0] + ' ' + f[1]; }).join(' · '), row);
      }
      if (!s.tiponly) {
        var y = self.Y(s.y[i]);
        if (anchorY == null) anchorY = y;
        svgEl('circle', { cx: r1(self.X(s.x[i])), cy: r1(y), r: 4.5, 'class': 'hl hover', style: 'fill:' + s.color }, self.overlay);
      }
    });

    (this.d.bands || []).forEach(function (band) {
      if (at >= band.a && at <= band.b) {
        htmlEl('div', 'tip-band', band.l + ' · ' + clockMs(band.a) + ' – ' + clockMs(band.b), tip);
      }
    });

    this.placeTip(cx, pos ? pos.y : (anchorY == null ? (b.t + b.b) / 2 : anchorY));
  };

  // pointAt picks the drawn point nearest to the pointer (scatter charts).
  Chart.prototype.pointAt = function (px, py) {
    var self = this, best = null, bestD = 34 * 34;
    this.tipSeries.forEach(function (s) {
      if (self.hidden[s.key] || s.tiponly) return;
      for (var i = 0; i < s.x.length; i++) {
        var dx = self.X(s.x[i]) - px, dy = self.Y(s.y[i]) - py, d = dx * dx + dy * dy;
        if (d < bestD) {
          bestD = d;
          best = { s: s, i: i };
        }
      }
    });
    if (!best) {
      this.hideTip();
      return;
    }
    this.showPoint(best.s, best.i);
  };

  Chart.prototype.stepPoint = function (dir) {
    var self = this, pts = [];
    this.tipSeries.forEach(function (s) {
      if (self.hidden[s.key] || s.tiponly) return;
      for (var i = 0; i < s.x.length; i++) pts.push({ s: s, i: i, x: s.x[i], y: s.y[i] });
    });
    if (!pts.length) return;
    pts.sort(function (a, b) { return a.x - b.x || a.y - b.y; });
    var cur = -1;
    if (this.lastPoint) {
      for (var k = 0; k < pts.length; k++) if (pts[k].s === this.lastPoint.s && pts[k].i === this.lastPoint.i) cur = k;
    }
    var next = pts[(cur + dir + pts.length) % pts.length];
    this.showPoint(next.s, next.i);
  };

  Chart.prototype.showPoint = function (s, i) {
    var self = this, b = this.box;
    this.lastPoint = { s: s, i: i };
    this.clearHover();
    var cx = this.X(s.x[i]), cy = this.Y(s.y[i]);
    svgEl('line', { x1: r1(cx), x2: r1(cx), y1: r1(cy), y2: b.b, 'class': 'crosshair hover' }, this.overlay);
    svgEl('line', { x1: b.l, x2: r1(cx), y1: r1(cy), y2: r1(cy), 'class': 'crosshair hover' }, this.overlay);
    svgEl('circle', { cx: r1(cx), cy: r1(cy), r: 7, 'class': 'ring hover' }, this.overlay);

    var tip = this.tip;
    tip.textContent = '';
    var info = s.info && s.info[i];
    var head = htmlEl('div', 'tip-head', null, tip);
    var title = htmlEl('b', null, info ? info.t : s.name, head);
    title.style.fontFamily = 'inherit';
    if (info) {
      (info.r || []).forEach(function (f) {
        var row = htmlEl('div', 'tip-field', null, tip);
        htmlEl('span', null, f[0], row);
        htmlEl('b', null, f[1], row);
      });
    } else {
      [[self.d.x, s.x[i]], [self.d.y, s.y[i]]].forEach(function (pair, k) {
        var row = htmlEl('div', 'tip-field', null, tip);
        htmlEl('span', null, k ? 'y' : 'x', row);
        htmlEl('b', null, valueLabel(pair[0], pair[1], s.digits), row);
      });
    }
    this.placeTip(cx, cy);
  };

  /* ---------- timestamps: zoom every time chart on a range ---------- */

  function focusRange(t0, t1, target) {
    var list = timeCharts();
    if (!list.length) return;
    var span = Math.max(t1 - t0, 0);
    var padding = Math.max(span * 0.35, 2);
    list.forEach(function (c) {
      c.mark = [t0, t1];
      c.applyView(t0 - padding, t1 + padding);
    });

    var section = target && doc.getElementById(target);
    if (section && section.tagName === 'DETAILS') section.open = true;
    var fig = section && section.querySelector('.chart[data-mode="x"]') || list[0].fig;
    if (!fig) return;
    fig.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'center' });
    // An instant (the worst frame) opens the tooltip on it.
    if (t1 - t0 < 1e-3) {
      list.forEach(function (c) { if (c.fig === fig) c.cursorAt(t0, null); });
    }
  }

  function bindTimestamp(a) {
    a.addEventListener('click', function (e) {
      e.preventDefault();
      var href = a.getAttribute('href') || '';
      focusRange(parseFloat(a.getAttribute('data-t0')), parseFloat(a.getAttribute('data-t1')), href.charAt(0) === '#' ? href.slice(1) : '');
      doc.querySelectorAll('tr.picked').forEach(function (tr) { tr.classList.remove('picked'); });
      var tr = a.closest('tr');
      if (tr) tr.classList.add('picked');
    });
  }

  /* ---------- tables ---------- */

  var UNITS = { 'Mb/s': 1e6, 'kb/s': 1e3, 'b/s': 1, 'MiB': 1048576, 'KiB': 1024 };

  // sortValue reads the number a cell shows: clocks, resolutions, rates,
  // sizes, percentages and plain numbers; NaN for text.
  function sortValue(text) {
    text = text.trim();
    if (text === '' || text === '–' || text === '-') return null;
    var m = /^(?:(\d+):)?(\d+):(\d+(?:\.\d+)?)$/.exec(text);
    if (m) return (+(m[1] || 0)) * 3600 + (+m[2]) * 60 + (+m[3]);
    m = /^(\d+)\s*[×x]\s*(\d+)/.exec(text);
    if (m) return (+m[1]) * (+m[2]);
    m = /^([-+]?\d*\.?\d+)\s*(Mb\/s|kb\/s|b\/s|MiB|KiB)/.exec(text);
    if (m) return (+m[1]) * UNITS[m[2]];
    m = /^[-+]?\d*\.?\d+/.exec(text);
    if (m) return +m[0];
    return NaN;
  }

  function enhanceTable(table) {
    var head = table.tHead && table.tHead.rows[0], body = table.tBodies[0];
    if (!head || !body) return;
    var rows = Array.prototype.slice.call(body.rows);
    rows.forEach(function (tr, i) { tr.dataset.order = i; });

    Array.prototype.forEach.call(head.cells, function (th, col) {
      // A column is numeric when every non-empty cell reads as a number.
      var values = rows.map(function (tr) { return tr.cells[col] ? sortValue(tr.cells[col].textContent) : null; });
      var numeric = values.some(function (v) { return v !== null && !isNaN(v); }) &&
        values.every(function (v) { return v === null || !isNaN(v); });
      if (!numeric && col > 0) {
        th.classList.add('txt');
        rows.forEach(function (tr) { if (tr.cells[col]) tr.cells[col].classList.add('txt'); });
      }
      if (rows.length < 2) return;

      var button = htmlEl('button', 'sort');
      button.type = 'button';
      while (th.firstChild) button.appendChild(th.firstChild);
      th.appendChild(button);
      button.addEventListener('click', function () {
        var dir = th.getAttribute('aria-sort') === 'ascending' ? -1 : 1;
        Array.prototype.forEach.call(head.cells, function (other) { other.removeAttribute('aria-sort'); });
        th.setAttribute('aria-sort', dir > 0 ? 'ascending' : 'descending');
        var keyed = Array.prototype.slice.call(body.rows).map(function (tr) {
          var t = tr.cells[col] ? tr.cells[col].textContent : '';
          return { tr: tr, v: numeric ? sortValue(t) : t.trim().toLowerCase(), o: +tr.dataset.order };
        });
        keyed.sort(function (a, b) {
          if (a.v === null && b.v === null) return a.o - b.o;
          if (a.v === null) return 1;
          if (b.v === null) return -1;
          var c = numeric ? a.v - b.v : a.v.localeCompare(b.v);
          return c ? c * dir : a.o - b.o;
        });
        keyed.forEach(function (k) { body.appendChild(k.tr); });
      });
    });

    rows.forEach(function (tr) {
      if (!tr.hasAttribute('data-t0')) return;
      var cell = tr.cells[+tr.getAttribute('data-link') || 0];
      var section = tr.closest('details');
      if (!cell || !section || !doc.querySelector('.chart[data-mode="x"]')) return;
      var a = htmlEl('a', 'ts');
      a.href = '#' + section.id;
      a.setAttribute('data-t0', tr.getAttribute('data-t0'));
      a.setAttribute('data-t1', tr.getAttribute('data-t1'));
      a.title = 'Show on the charts';
      while (cell.firstChild) a.appendChild(cell.firstChild);
      cell.appendChild(a);
      bindTimestamp(a);
    });
  }

  // addExport offers a table as comma-separated values, in the order shown.
  function addExport(table) {
    var wrap = table.closest('.table-wrap');
    if (!wrap || !table.tBodies[0] || table.tBodies[0].rows.length < 2) return;
    var bar = htmlEl('div', 'table-tools');
    var button = htmlEl('button', 'copy-all', 'Copy as CSV', bar);
    button.type = 'button';
    button.addEventListener('click', function () {
      var quote = function (cell) {
        var text = cell.textContent.trim();
        return /[",\n]/.test(text) ? '"' + text.replace(/"/g, '""') + '"' : text;
      };
      copyText(Array.prototype.map.call(table.rows, function (tr) {
        return Array.prototype.map.call(tr.cells, quote).join(',');
      }).join('\n'), button, 'Table copied as CSV');
    });
    wrap.parentNode.insertBefore(bar, wrap.nextSibling);
  }

  /* ---------- monitor: the timeline drives every time chart ---------- */

  var monitors = [];

  function Monitor(fig) {
    var self = this;
    this.fig = fig;
    this.seconds = parseFloat(fig.getAttribute('data-seconds'));
    this.tracks = fig.querySelector('.tracks');
    this.axis = fig.querySelector('.ruler .track');
    this.code = fig.querySelector('.timecode');
    this.all = fig.querySelector('.show-all');
    this.at = null;
    this.cells = Array.prototype.map.call(fig.querySelectorAll('.cell.shot'), function (el) {
      return { el: el, t0: parseFloat(el.getAttribute('data-t0')), t1: parseFloat(el.getAttribute('data-t1')) };
    });
    this.lanes = Array.prototype.map.call(fig.querySelectorAll('.lane'), function (el) {
      var out = el.querySelector('.lane-value'), values = el.getAttribute('data-values');
      return { out: out, rest: out.textContent, unit: el.getAttribute('data-unit'), digits: +el.getAttribute('data-digits'), values: values ? values.split(',') : null };
    });
    this.head = htmlEl('i', 'playhead', null, this.tracks);
    this.win = htmlEl('i', 'window', null, this.tracks);
    this.head.hidden = this.win.hidden = true;
    fig.querySelector('.monitor-tools').hidden = false;
    this.code.textContent = clockMs(0);

    this.tracks.tabIndex = 0;
    this.tracks.setAttribute('role', 'group');
    this.tracks.setAttribute('aria-label', 'Timeline. Arrow keys move the playhead, Enter zooms the charts on the shot, Escape shows all.');
    this.tracks.addEventListener('pointermove', function (e) { self.onMove(e); });
    this.tracks.addEventListener('pointerleave', function () { if (!self.drag) self.point(null); });
    this.tracks.addEventListener('pointerdown', function (e) {
      if (e.button) return;
      self.drag = { from: self.time(e), x: e.clientX, target: e.target };
      if (e.pointerType === 'mouse') self.tracks.setPointerCapture(e.pointerId);
    });
    this.tracks.addEventListener('pointerup', function (e) { self.onUp(e); });
    this.tracks.addEventListener('pointercancel', function () { self.drag = null; });
    this.tracks.addEventListener('dblclick', function () { self.reset(); });
    this.tracks.addEventListener('keydown', function (e) { self.onKey(e); });
    this.tracks.addEventListener('blur', function () { self.point(null); });
    this.all.addEventListener('click', function () { self.reset(); });
  }

  Monitor.prototype.time = function (e) {
    var r = this.axis.getBoundingClientRect();
    return Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * this.seconds;
  };

  // place sets a mark of the tracks at a time, over the width of the axis.
  Monitor.prototype.place = function (el, t0, t1) {
    var r = this.axis.getBoundingClientRect(), box = this.tracks.getBoundingClientRect();
    el.style.left = (r.left - box.left + t0 / this.seconds * r.width) + 'px';
    if (t1 != null) el.style.width = Math.max(2, (t1 - t0) / this.seconds * r.width) + 'px';
    el.hidden = false;
  };

  // readAt puts the playhead at time t and reads every lane there; null
  // brings the averages back.
  Monitor.prototype.readAt = function (t) {
    var self = this;
    this.at = t;
    this.head.hidden = t == null;
    this.fig.classList.toggle('reading', t != null);
    this.code.textContent = clockMs(t || 0);
    if (t != null) this.place(this.head, Math.min(t, this.seconds));
    this.lanes.forEach(function (l) {
      if (!l.values) return;
      if (t == null) { l.out.textContent = l.rest; return; }
      var v = l.values[Math.min(l.values.length - 1, Math.floor(t / self.seconds * l.values.length))];
      l.out.textContent = v === '' || v == null ? '–' : l.unit === 'number' ? (+v).toFixed(l.digits) : valueLabel(l.unit, +v, l.digits);
    });
  };

  // point reads time t here and shows the same instant on every chart.
  Monitor.prototype.point = function (t) {
    this.readAt(t);
    timeCharts().forEach(function (c) { c.ghostAt(t); });
  };

  // showWindow frames what the charts show, unless they show everything.
  Monitor.prototype.showWindow = function (a, b) {
    a = Math.max(0, a);
    b = Math.min(this.seconds, b);
    var whole = b <= a || b - a >= this.seconds * 0.995;
    this.range = whole ? null : [a, b];
    this.all.disabled = whole;
    if (whole) this.win.hidden = true;
    else this.place(this.win, a, b);
  };

  Monitor.prototype.zoom = function (a, b) {
    timeCharts().forEach(function (c) { c.mark = null; c.applyView(a, b); });
    this.showWindow(a, b);
  };

  Monitor.prototype.reset = function () {
    var list = timeCharts();
    list.forEach(function (c) { c.mark = null; c.applyView(c.full[0], c.full[1]); });
    this.showWindow(0, this.seconds);
  };

  Monitor.prototype.onMove = function (e) {
    var t = this.time(e);
    this.point(t);
    if (this.drag && Math.abs(e.clientX - this.drag.x) > 5) this.place(this.win, Math.min(t, this.drag.from), Math.max(t, this.drag.from));
  };

  Monitor.prototype.onUp = function (e) {
    var d = this.drag, t = this.time(e);
    this.drag = null;
    if (!d) return;
    if (Math.abs(e.clientX - d.x) > 5) {
      this.zoom(Math.min(t, d.from), Math.max(t, d.from));
      return;
    }
    var cell = d.target.closest && d.target.closest('.cell');
    if (!cell) return;
    var t0 = parseFloat(cell.getAttribute('data-t0')), t1 = parseFloat(cell.getAttribute('data-t1'));
    // A keyframe or a short event is shown with what surrounds it.
    var pad = Math.max((t1 - t0) * 0.05, t1 - t0 < 1 ? 1 : 0);
    this.zoom(t0 - pad, t1 + pad);
  };

  Monitor.prototype.onKey = function (e) {
    var self = this, step = this.seconds / (e.shiftKey ? 20 : 200), t = this.at == null ? 0 : this.at;
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      this.point(Math.max(0, Math.min(this.seconds, t + (e.key === 'ArrowRight' ? step : -step))));
    } else if (e.key === 'Enter') {
      var shot = this.cells.filter(function (c) { return t >= c.t0 && t < c.t1; })[0];
      if (shot) self.zoom(shot.t0, shot.t1);
    } else if (e.key === 'Escape') {
      this.reset();
    } else return;
    e.preventDefault();
  };

  function setupMonitors() {
    doc.querySelectorAll('.monitor[data-seconds]').forEach(function (fig) { monitors.push(new Monitor(fig)); });
    window.addEventListener('resize', function () {
      monitors.forEach(function (m) { if (m.range) m.place(m.win, m.range[0], m.range[1]); });
    });
    // A rung and its screen light up together.
    doc.querySelectorAll('.board').forEach(function (board) {
      var screens = board.querySelectorAll('.screen'), rungs = board.querySelectorAll('.rung');
      var light = function (list) {
        rungs.forEach(function (r) { r.classList.toggle('on', list.indexOf(r.getAttribute('data-rung')) >= 0); });
        screens.forEach(function (s) {
          s.classList.toggle('on', s.getAttribute('data-rungs').split(' ').some(function (n) { return list.indexOf(n) >= 0; }));
        });
      };
      rungs.forEach(function (r) { r.addEventListener('pointerenter', function () { light([r.getAttribute('data-rung')]); }); });
      screens.forEach(function (s) { s.addEventListener('pointerenter', function () { light(s.getAttribute('data-rungs').split(' ')); }); });
      board.addEventListener('pointerleave', function () { light([]); });
    });
  }

  /* ---------- copy ---------- */

  function copyText(text, button, message) {
    var done = function () {
      if (button) {
        var label = button.textContent;
        button.textContent = 'Copied';
        button.classList.add('done');
        setTimeout(function () { button.textContent = label; button.classList.remove('done'); }, 1400);
      }
      toast(message || 'Copied to the clipboard');
    };
    var fallback = function () {
      var area = htmlEl('textarea', null, null, doc.body);
      area.value = text;
      area.setAttribute('readonly', '');
      area.style.position = 'fixed';
      area.style.opacity = '0';
      area.select();
      try {
        doc.execCommand('copy');
        done();
      } catch (err) {
        toast('Copy failed: select the text instead');
      }
      doc.body.removeChild(area);
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done, fallback);
    } else {
      fallback();
    }
  }

  function enhanceCommands(box) {
    var cmds = box.querySelectorAll('.cmd');
    cmds.forEach(function (cmd) {
      var button = cmd.querySelector('.copy');
      button.hidden = false;
      button.setAttribute('aria-label', 'Copy this command');
      button.addEventListener('click', function () { copyText(cmd.querySelector('code').textContent, button); });
    });
    if (cmds.length > 1) {
      var head = htmlEl('div', 'commands-head');
      var all = htmlEl('button', 'copy-all', 'Copy all ' + cmds.length + ' commands', head);
      all.type = 'button';
      all.addEventListener('click', function () {
        copyText(Array.prototype.map.call(cmds, function (c) { return c.querySelector('code').textContent; }).join('\n'), all);
      });
      box.insertBefore(head, box.firstChild);
    }
  }

  /* ---------- theme, sections, navigation ---------- */

  function effectiveTheme() {
    var t = root.getAttribute('data-theme');
    if (t) return t;
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }

  function setupTools() {
    var theme = doc.querySelector('[data-action="theme"]');
    if (theme) {
      theme.hidden = false;
      theme.addEventListener('click', function () {
        var next = effectiveTheme() === 'dark' ? 'light' : 'dark';
        root.setAttribute('data-theme', next);
        try { localStorage.setItem('qc-theme', next); } catch (err) { /* storage may be disabled */ }
      });
    }

    var print = doc.querySelector('[data-action="print"]');
    if (print && window.print) {
      print.hidden = false;
      print.addEventListener('click', function () { window.print(); });
    }

    var sections = doc.querySelectorAll('details.section');
    var collapse = doc.querySelector('[data-action="collapse"]');
    if (collapse && sections.length) {
      collapse.hidden = false;
      collapse.addEventListener('click', function () {
        var anyOpen = Array.prototype.some.call(sections, function (s) { return s.open; });
        sections.forEach(function (s) { s.open = !anyOpen; });
        root.classList.toggle('all-closed', anyOpen);
      });
    }

    // Links to a collapsed section open it: the navigation, the verdict,
    // the "go to" links of findings, the search.
    doc.addEventListener('click', function (e) {
      var a = e.target.closest && e.target.closest('a[href^="#"]');
      if (!a || a.classList.contains('ts')) return;
      var id = a.getAttribute('href').slice(1);
      openId(id);
      // A section's link icon copies the address of the section.
      if (a.classList.contains('permalink')) {
        e.preventDefault();
        if (history.replaceState) history.replaceState(null, '', '#' + id);
        copyText(location.href, null, 'Link to the section copied');
      }
    });

    // A link straight to a collapsed section (report.html#s-encoding-commands)
    // opens it, on load and when the anchor changes.
    function openTarget() {
      if (location.hash) openId(location.hash.slice(1));
    }

    openTarget();
    window.addEventListener('hashchange', openTarget);
    watchNav();
    setupFilters();
    setupPrint();
  }

  function openId(id) {
    var target = id && doc.getElementById(id);
    if (target && target.tagName === 'DETAILS') target.open = true;
  }

  // watchNav highlights the navigation link of the section in view and
  // keeps it visible in the navigation.
  function watchNav() {
    if (!('IntersectionObserver' in window)) return;
    var links = {};
    doc.querySelectorAll('.nav a').forEach(function (a) { links[a.getAttribute('href').slice(1)] = a; });
    var current = null;
    var activate = function (a) {
      if (!a || a === current) return;
      if (current) current.classList.remove('active');
      a.classList.add('active');
      current = a;
      var nav = a.closest('.nav'), box = nav.getBoundingClientRect(), r = a.getBoundingClientRect();
      if (nav.scrollWidth > nav.clientWidth + 1) {
        if (r.left < box.left || r.right > box.right - 150) nav.scrollLeft += r.left - box.left - 16;
      } else {
        var side = nav.closest('.sidebar');
        var sb = side.getBoundingClientRect();
        if (r.top < sb.top + 60 || r.bottom > sb.bottom - 16) side.scrollTop += r.top - sb.top - sb.height / 2;
      }
    };
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) activate(links[entry.target.id]);
      });
    }, { rootMargin: '-15% 0px -70% 0px' });
    // The last sections may never reach the top band: at the bottom of the
    // page, the last link is the current one.
    var all = doc.querySelectorAll('.nav a');
    window.addEventListener('scroll', function () {
      if (window.innerHeight + window.scrollY >= doc.documentElement.scrollHeight - 4) activate(all[all.length - 1]);
    }, { passive: true });
    Object.keys(links).forEach(function (id) {
      var el = doc.getElementById(id);
      if (el) io.observe(el);
    });
  }

  // setupFilters adds a segmented control above the findings: every one,
  // or one kind.
  function setupFilters() {
    var box = doc.querySelector('.findings .filters');
    var items = doc.querySelectorAll('.findings .finding');
    var stacks = doc.querySelectorAll('.findings .bundle');
    if (!box || items.length < 2) return;
    var passed = doc.querySelector('.findings .passed');
    var kinds = [['all', 'All'], ['blocking', 'Blocking'], ['warn', 'Warnings'], ['info', 'Notes'], ['ok', 'Passed']];
    var counts = { all: items.length };
    items.forEach(function (li) { counts[li.dataset.level] = (counts[li.dataset.level] || 0) + 1; });
    var shown = kinds.filter(function (k) { return counts[k[0]]; });
    if (shown.length < 3) return;
    var buttons = shown.map(function (k) {
      var b = htmlEl('button', null, k[1] + ' ', box);
      b.type = 'button';
      htmlEl('b', null, String(counts[k[0]]), b);
      b.setAttribute('aria-pressed', k[0] === 'all' ? 'true' : 'false');
      b.addEventListener('click', function () {
        buttons.forEach(function (o) { o.setAttribute('aria-pressed', o === b ? 'true' : 'false'); });
        [items, stacks].forEach(function (list) {
          list.forEach(function (li) { li.hidden = k[0] !== 'all' && li.dataset.level !== k[0]; });
        });
        if (passed) {
          passed.hidden = k[0] !== 'all' && k[0] !== 'ok';
          if (k[0] === 'ok') passed.open = true;
        }
      });
      return b;
    });
    box.hidden = false;
  }

  // Printing opens every section, method and list, in the light theme.
  function setupPrint() {
    var printState = null;
    window.addEventListener('beforeprint', function () {
      var all = doc.querySelectorAll('details');
      printState = { theme: root.getAttribute('data-theme'), all: all, open: Array.prototype.map.call(all, function (d) { return d.open; }) };
      root.setAttribute('data-theme', 'light');
      all.forEach(function (d) { d.open = true; });
      doc.querySelectorAll('.findings [hidden]').forEach(function (el) { if (!el.classList.contains('filters')) el.hidden = false; });
    });
    window.addEventListener('afterprint', function () {
      if (!printState) return;
      if (printState.theme) root.setAttribute('data-theme', printState.theme); else root.removeAttribute('data-theme');
      printState.all.forEach(function (d, i) { d.open = printState.open[i]; });
      printState = null;
    });
  }

  /* ---------- search: jump to a section or finding ---------- */

  function setupPalette() {
    var trigger = doc.querySelector('[data-action="search"]');
    var entries = [];
    doc.querySelectorAll('.nav a').forEach(function (a) {
      var isArea = !!a.closest('.nav-title');
      entries.push({ text: a.textContent.trim(), where: isArea ? 'Area' : 'Section', cls: isArea ? 'area-item' : 'section-item', id: a.getAttribute('href').slice(1) });
    });
    doc.querySelectorAll('.findings .finding').forEach(function (li, i) {
      if (!li.id) li.id = 'f-' + (i + 1);
      var text = li.querySelector('.finding-text'), scope = text.querySelector('.scope');
      var words = scope ? scope.textContent + ' · ' + text.textContent.slice(scope.textContent.length) : text.textContent;
      entries.push({ text: words.trim(), where: li.querySelector('.level').textContent, cls: li.dataset.level, id: li.id });
    });
    if (!trigger || !entries.length) return;

    var box = htmlEl('div', 'palette', null, doc.body);
    box.hidden = true;
    box.setAttribute('role', 'dialog');
    box.setAttribute('aria-modal', 'true');
    box.setAttribute('aria-label', 'Jump to');
    var panel = htmlEl('div', 'palette-box', null, box);
    var field = htmlEl('label', 'palette-input', null, panel);
    field.appendChild(trigger.querySelector('svg').cloneNode(true));
    var input = htmlEl('input', null, null, field);
    input.type = 'text';
    input.placeholder = 'Jump to a section or finding…';
    input.setAttribute('aria-label', 'Jump to a section or finding');
    input.setAttribute('aria-controls', 'qc-palette-list');
    input.setAttribute('autocomplete', 'off');
    var list = htmlEl('ul', 'palette-list', null, panel);
    list.id = 'qc-palette-list';
    list.setAttribute('role', 'listbox');
    var foot = htmlEl('div', 'palette-foot', null, panel);
    [['↑↓', 'move'], ['↵', 'open'], ['esc', 'close']].forEach(function (k) {
      var s = htmlEl('span', null, null, foot);
      htmlEl('kbd', null, k[0], s);
      s.appendChild(doc.createTextNode(' ' + k[1]));
    });
    var matches = [], sel = 0, back = null;

    function draw() {
      var q = input.value.trim().toLowerCase();
      matches = entries.filter(function (e) { return !q || e.text.toLowerCase().indexOf(q) >= 0 || e.where.toLowerCase().indexOf(q) >= 0; });
      sel = Math.min(sel, Math.max(matches.length - 1, 0));
      list.textContent = '';
      if (!matches.length) htmlEl('li', 'palette-empty', 'Nothing matches', list);
      matches.forEach(function (e, i) {
        var li = htmlEl('li', e.cls, null, list);
        li.setAttribute('role', 'option');
        li.setAttribute('aria-selected', i === sel ? 'true' : 'false');
        htmlEl('i', null, null, li);
        htmlEl('span', null, e.text, li);
        htmlEl('small', null, e.where, li);
        li.addEventListener('mousemove', function () { if (sel !== i) { sel = i; mark(); } });
        li.addEventListener('click', function () { go(e); });
      });
    }

    function mark() {
      Array.prototype.forEach.call(list.children, function (li, i) {
        li.setAttribute('aria-selected', i === sel ? 'true' : 'false');
        if (i === sel && li.scrollIntoView) li.scrollIntoView({ block: 'nearest' });
      });
    }

    function open() {
      back = doc.activeElement;
      box.hidden = false;
      input.value = '';
      sel = 0;
      draw();
      input.focus();
    }

    function close() {
      box.hidden = true;
      if (back && back.focus) back.focus();
    }

    function go(e) {
      box.hidden = true;
      openId(e.id);
      var el = doc.getElementById(e.id);
      if (!el) return;
      var passed = el.closest('details.passed');
      if (passed) passed.open = true;
      var stack = el.closest('.bundle');
      if (stack) {
        stack.hidden = false;
        stack.querySelector('details').open = true;
      }
      if (el.hidden) el.hidden = false;
      el.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'start' });
      if (history.replaceState) history.replaceState(null, '', '#' + e.id);
      var focusable = el.querySelector('summary') || el;
      if (!focusable.hasAttribute('tabindex') && focusable === el) el.setAttribute('tabindex', '-1');
      focusable.focus({ preventScroll: true });
    }

    input.addEventListener('input', function () { sel = 0; draw(); });
    input.addEventListener('keydown', function (e) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % Math.max(matches.length, 1);
        mark();
        e.preventDefault();
      } else if (e.key === 'Enter' && matches[sel]) {
        go(matches[sel]);
        e.preventDefault();
      }
    });
    box.addEventListener('keydown', function (e) { if (e.key === 'Escape') { close(); e.preventDefault(); } });
    box.addEventListener('pointerdown', function (e) { if (e.target === box) close(); });
    trigger.hidden = false;
    trigger.addEventListener('click', open);
    doc.addEventListener('keydown', function (e) {
      var t = e.target, typing = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable);
      if ((e.key === 'k' && (e.metaKey || e.ctrlKey)) || (e.key === '/' && !typing && box.hidden)) {
        e.preventDefault();
        if (box.hidden) open(); else close();
      }
    });
  }

  /* ---------- start ---------- */

  /* ---------- surfaces ---------- */

  // The geometry of svg/surface.go: the picture drawn here replaces the
  // static one, seen from the same angles until the reader turns it.
  var S_YAW = -0.62, S_PITCH = 0.5, S_HALF_X = 1, S_HALF_Y = 0.8, S_RISE = 1.3, S_SCALE = 0.31, S_CENTRE = 0.47;
  var S_LABEL = 0.16, S_NAME = 0.52, S_LEAN = 0.35, S_FAINT = 16, S_LEVELS = 4, S_TICK = 4;
  // A change of shape takes S_TWEEN ms, a played shape stays S_HOLD ms, and
  // the pointer reads the corner within S_REACH units of it.
  var S_TWEEN = 550, S_HOLD = 1800, S_REACH = 28, S_MIN_PITCH = 0.12, S_MAX_PITCH = 1.25;

  function Surface(fig, d) {
    this.fig = fig;
    this.d = d;
    this.plotEl = fig.querySelector('.plot');
    this.svg = fig.querySelector('svg');
    this.w = this.svg.viewBox.baseVal.width;
    this.h = this.svg.viewBox.baseVal.height;
    this.cols = d.cols.length;
    this.rows = d.rows.length;
    this.yaw = S_YAW;
    this.pitch = S_PITCH;
    this.shape = 0;
    this.z = d.shapes[0].z.map(function (z) { return z.slice(); });
    this.shade = d.shapes[0].shade.slice();
    this.hover = -1;
    this.playing = null;
    this.tween = null;
    this.build();
    this.render();
  }

  Surface.prototype.level = function (k, v) {
    var p = this.d.panels[k];
    if (p.max <= p.min) return 0;
    var l = p.log ? Math.log(Math.max(v, 1e-9) / p.min) / Math.log(p.max / p.min) : (v - p.min) / (p.max - p.min);
    return Math.max(0, Math.min(1, l));
  };

  Surface.prototype.value = function (k, level) {
    var p = this.d.panels[k];
    return p.log ? p.min * Math.pow(p.max / p.min, level) : p.min + level * (p.max - p.min);
  };

  Surface.prototype.fx = function (i) {
    var c = this.d.cols, first = c[0], last = c[c.length - 1];
    return last === first ? 0 : ((c[i] - first) / (last - first) * 2 - 1) * S_HALF_X;
  };

  Surface.prototype.fy = function (j) {
    return this.rows < 2 ? 0 : (j / (this.rows - 1) * 2 - 1) * S_HALF_Y;
  };

  // project returns where the point (x, y) of the floor of panel k raised
  // to z is drawn, and its depth: the larger, the nearer.
  Surface.prototype.project = function (k, x, y, z) {
    var pw = this.w / this.d.panels.length, scale = pw * S_SCALE;
    var across = x * Math.cos(this.yaw) - y * Math.sin(this.yaw);
    var depth = x * Math.sin(this.yaw) + y * Math.cos(this.yaw);
    return [pw * (k + 0.5) + scale * across,
      this.h * S_CENTRE + scale * (depth * Math.sin(this.pitch) - (z - 0.5) * S_RISE * Math.cos(this.pitch)), depth];
  };

  Surface.prototype.corner = function (k, i, j, values) {
    return this.project(k, this.fx(i), this.fy(j), this.level(k, values[j * this.cols + i]));
  };

  Surface.prototype.tick = function (k, v) {
    return this.d.panels[k].unit === 'bitrate' ? bitrateLabel(v) : String(Math.round(v));
  };

  // points joins projected points for a polygon or a polyline.
  function joinPoints(list) {
    return list.map(function (p) { return r1(p[0]) + ',' + r1(p[1]); }).join(' ');
  }

  function line(cls, a, b, parent) {
    svgEl('line', { 'class': cls, x1: r1(a[0]), y1: r1(a[1]), x2: r1(b[0]), y2: r1(b[1]) }, parent);
  }

  Surface.prototype.floor = function (k, g) {
    var self = this, corners = [[-1, -1], [1, -1], [1, 1], [-1, 1]];
    // The post stands on the corner drawn leftmost.
    var post = corners[0], leftmost = Infinity;
    var outline = corners.map(function (c) {
      var p = self.project(k, c[0] * S_HALF_X, c[1] * S_HALF_Y, 0);
      if (p[0] < leftmost) { leftmost = p[0]; post = c; }
      return p;
    });
    svgEl('polygon', { 'class': 'floor', points: joinPoints(outline) }, g);

    // The sides nearest to the reader: where labels hide nothing. Labels
    // hang away from the floor: the way their side leans.
    var nearY = Math.cos(this.yaw) < 0 ? -1 : 1, nearX = Math.sin(this.yaw) < 0 ? -1 : 1;
    var hang = function (lean) { return lean < -S_LEAN ? 'end' : lean > S_LEAN ? 'start' : 'middle'; };
    var colAnchor = hang(-nearY * Math.sin(this.yaw)), rowAnchor = hang(nearX * Math.cos(this.yaw));
    var text = function (p, label, cls, anchor, lift) {
      svgEl('text', { 'class': 'axis' + (cls ? ' ' + cls : ''), x: r1(p[0]), y: r1(p[1] + (lift == null ? 4 : lift)), 'text-anchor': anchor }, g).textContent = label;
    };
    this.d.cols.forEach(function (col, i) { text(self.project(k, self.fx(i), nearY * (S_HALF_Y + S_LABEL), 0), col, '', colAnchor); });
    text(this.project(k, 0, nearY * (S_HALF_Y + S_NAME), 0), this.d.colTitle, 'name', colAnchor);
    this.d.rows.forEach(function (row, j) { text(self.project(k, nearX * (S_HALF_X + S_LABEL), self.fy(j), 0), row, '', rowAnchor); });
    text(this.project(k, nearX * (S_HALF_X + S_NAME), 0, 0), this.d.rowTitle, 'name', rowAnchor);

    line('baseline', this.project(k, post[0] * S_HALF_X, post[1] * S_HALF_Y, 0), this.project(k, post[0] * S_HALF_X, post[1] * S_HALF_Y, 1), g);
    for (var n = 0; n <= S_LEVELS; n++) {
      var p = this.project(k, post[0] * S_HALF_X, post[1] * S_HALF_Y, n / S_LEVELS);
      line('tick', [p[0] - S_TICK, p[1]], p, g);
      // The lowest level is written above its tick: the labels of the
      // floor start under it.
      text([p[0] - S_TICK - 3, p[1]], this.tick(k, this.value(k, n / S_LEVELS)), '', 'end', n ? 4 : -2);
    }
  };

  // outline joins the corners of the first shape along the rows and the
  // columns: what another shape is read against.
  Surface.prototype.outline = function (k, g) {
    var self = this, mean = this.d.shapes[0].z[k], i, j, pts;
    for (j = 0; j < this.rows; j++) {
      pts = [];
      for (i = 0; i < this.cols; i++) pts.push(self.corner(k, i, j, mean));
      svgEl('polyline', { 'class': 'ghost', points: joinPoints(pts) }, g);
    }
    for (i = 0; i < this.cols; i++) {
      pts = [];
      for (j = 0; j < this.rows; j++) pts.push(self.corner(k, i, j, mean));
      svgEl('polyline', { 'class': 'ghost', points: joinPoints(pts) }, g);
    }
  };

  Surface.prototype.render = function () {
    var self = this, d = this.d, frame = doc.createDocumentFragment();
    d.panels.forEach(function (panel, k) {
      var pw = self.w / d.panels.length, faces = [], i, j;
      var g = svgEl('g', { 'class': 'surface-panel' }, frame);
      svgEl('text', { 'class': 'panel-title', x: r1(pw * (k + 0.5)), y: 16, 'text-anchor': 'middle' }, g).textContent = panel.name;
      self.floor(k, g);
      for (j = 0; j < self.rows - 1; j++) {
        for (i = 0; i < self.cols - 1; i++) {
          var pts = [], depth = 0, shade = 0;
          [[i, j], [i + 1, j], [i + 1, j + 1], [i, j + 1]].forEach(function (c) {
            var p = self.corner(k, c[0], c[1], self.z[k]);
            pts.push(p);
            depth += p[2];
            shade += self.shade[c[1] * self.cols + c[0]] / 4;
          });
          faces.push({ pts: joinPoints(pts), depth: depth, shade: shade });
        }
      }
      faces.sort(function (a, b) { return a.depth - b.depth; });
      faces.forEach(function (f) {
        svgEl('polygon', { 'class': 'face', points: f.pts,
          fill: 'color-mix(in oklab, ' + d.color + ' ' + Math.round(S_FAINT + (100 - S_FAINT) * f.shade) + '%, var(--surface-3))' }, g);
      });
      if (self.shape === 0 && !self.tween && d.lo && d.hi && d.lo[k] && d.hi[k]) {
        for (j = 0; j < self.rows; j++) {
          for (i = 0; i < self.cols; i++) line('spread', self.corner(k, i, j, d.lo[k]), self.corner(k, i, j, d.hi[k]), g);
        }
      }
      if (self.shape !== 0 || self.tween) self.outline(k, g);
      if (self.hover >= 0) {
        var at = self.corner(k, self.hover % self.cols, Math.floor(self.hover / self.cols), self.z[k]);
        svgEl('circle', { 'class': 'ring', cx: r1(at[0]), cy: r1(at[1]), r: 6 }, g);
      }
    });
    this.svg.replaceChildren(frame);
  };

  // show morphs the surfaces into shape n.
  Surface.prototype.show = function (n) {
    var self = this, target = this.d.shapes[n];
    this.shape = n;
    this.select.value = String(n);
    this.caption.textContent = target.name;
    cancelAnimationFrame(this.frame);
    if (reduceMotion) {
      this.z = target.z.map(function (z) { return z.slice(); });
      this.shade = target.shade.slice();
      this.tween = null;
      this.render();
      this.refreshTip();
      return;
    }
    var fromZ = this.z.map(function (z) { return z.slice(); }), fromShade = this.shade.slice(), t0 = null;
    this.tween = true;
    var step = function (now) {
      if (t0 === null) t0 = now;
      var t = Math.min(1, (now - t0) / S_TWEEN), e = t * t * (3 - 2 * t);
      self.z = fromZ.map(function (z, k) { return z.map(function (v, i) {
        // Bitrates move along their log scale, as they are drawn.
        var to = target.z[k][i];
        return self.d.panels[k].log && v > 0 && to > 0 ? v * Math.pow(to / v, e) : v + (to - v) * e;
      }); });
      self.shade = fromShade.map(function (v, i) { return v + (target.shade[i] - v) * e; });
      if (t >= 1) self.tween = null;
      self.render();
      if (t < 1) self.frame = requestAnimationFrame(step);
      else self.refreshTip();
    };
    this.frame = requestAnimationFrame(step);
  };

  Surface.prototype.play = function (on) {
    var self = this;
    clearInterval(this.playing);
    this.playing = null;
    if (on) {
      this.show((this.shape + 1) % this.d.shapes.length);
      this.playing = setInterval(function () { self.show((self.shape + 1) % self.d.shapes.length); }, S_HOLD);
    }
    this.playBtn.textContent = on ? 'Pause' : 'Play titles';
    this.playBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
  };

  Surface.prototype.build = function () {
    var self = this, d = this.d, tools = this.fig.querySelector('.surface-tools');
    this.caption = htmlEl('span', 'surface-caption', d.shapes[0].name);
    this.select = htmlEl('select', null, null, tools);
    this.select.setAttribute('aria-label', 'Title shown');
    d.shapes.forEach(function (shape, n) {
      var o = htmlEl('option', null, shape.name, self.select);
      o.value = String(n);
    });
    this.select.addEventListener('change', function () { self.play(false); self.show(Number(self.select.value)); });
    this.playBtn = htmlEl('button', null, 'Play titles', tools);
    this.playBtn.type = 'button';
    this.playBtn.addEventListener('click', function () { self.play(!self.playing); });
    var reset = htmlEl('button', null, 'Reset view', tools);
    reset.type = 'button';
    reset.addEventListener('click', function () { self.yaw = S_YAW; self.pitch = S_PITCH; self.render(); });
    tools.hidden = d.shapes.length < 2;
    this.plotEl.appendChild(this.caption);

    this.tip = htmlEl('div', 'tip', null, this.plotEl);
    this.tip.hidden = true;
    this.plotEl.setAttribute('data-turns', '');
    this.plotEl.tabIndex = 0;
    this.plotEl.setAttribute('aria-label', 'Surfaces: drag or use the arrow keys to turn them');

    var drag = null;
    var local = function (e) {
      var rect = self.svg.getBoundingClientRect();
      return [(e.clientX - rect.left) * self.w / rect.width, (e.clientY - rect.top) * self.h / rect.height];
    };
    this.plotEl.addEventListener('pointerdown', function (e) {
      if (e.button) return;
      drag = { x: e.clientX, y: e.clientY, yaw: self.yaw, pitch: self.pitch };
      self.plotEl.setPointerCapture(e.pointerId);
      self.hideTip();
    });
    this.plotEl.addEventListener('pointermove', function (e) {
      if (drag) {
        self.yaw = drag.yaw - (e.clientX - drag.x) * 0.01;
        self.pitch = Math.max(S_MIN_PITCH, Math.min(S_MAX_PITCH, drag.pitch + (e.clientY - drag.y) * 0.006));
        self.render();
        return;
      }
      self.pointAt(local(e));
    });
    var release = function () { drag = null; };
    this.plotEl.addEventListener('pointerup', release);
    this.plotEl.addEventListener('pointercancel', release);
    this.plotEl.addEventListener('pointerleave', function () { if (!drag) self.hideTip(); });
    this.plotEl.addEventListener('keydown', function (e) {
      var turn = { ArrowLeft: [0.12, 0], ArrowRight: [-0.12, 0], ArrowUp: [0, -0.08], ArrowDown: [0, 0.08] }[e.key];
      if (!turn) return;
      e.preventDefault();
      self.yaw += turn[0];
      self.pitch = Math.max(S_MIN_PITCH, Math.min(S_MAX_PITCH, self.pitch + turn[1]));
      self.render();
    });
  };

  // pointAt reads the corner nearest to pos, on whichever panel it is.
  Surface.prototype.pointAt = function (pos) {
    var best = -1, reach = S_REACH * S_REACH, at = null;
    for (var k = 0; k < this.d.panels.length; k++) {
      for (var n = 0; n < this.rows * this.cols; n++) {
        var p = this.corner(k, n % this.cols, Math.floor(n / this.cols), this.z[k]);
        var dist = (p[0] - pos[0]) * (p[0] - pos[0]) + (p[1] - pos[1]) * (p[1] - pos[1]);
        if (dist < reach) { reach = dist; best = n; at = p; }
      }
    }
    if (best < 0) { this.hideTip(); return; }
    this.at = at;
    if (best !== this.hover) { this.hover = best; this.render(); }
    this.refreshTip();
  };

  Surface.prototype.hideTip = function () {
    this.tip.hidden = true;
    if (this.hover >= 0) { this.hover = -1; this.render(); }
  };

  Surface.prototype.refreshTip = function () {
    if (this.hover < 0 || !this.at) return;
    var self = this, d = this.d, n = this.hover, tip = this.tip;
    tip.textContent = '';
    var head = htmlEl('div', 'tip-head', null, tip);
    htmlEl('b', null, d.rows[Math.floor(n / this.cols)] + ' · ' + d.colTitle + ' ' + d.cols[n % this.cols], head);
    var fields = function (label, read) {
      htmlEl('div', 'tip-sep', label, tip);
      d.panels.forEach(function (panel, k) {
        var row = htmlEl('div', 'tip-field', null, tip);
        htmlEl('span', null, panel.name.replace(/ \(.*/, ''), row);
        htmlEl('b', null, read(k), row);
      });
    };
    var one = function (k, v) { return valueLabel(d.panels[k].unit, v, 1); };
    fields(d.shapes[this.shape].name, function (k) { return one(k, d.shapes[self.shape].z[k][n]); });
    if (this.shape !== 0) fields(d.shapes[0].name, function (k) { return one(k, d.shapes[0].z[k][n]); });
    else if (d.lo && d.hi) fields('Lowest to highest title', function (k) { return one(k, d.lo[k][n]) + ' – ' + one(k, d.hi[k][n]); });

    var rect = this.svg.getBoundingClientRect(), scale = rect.width / this.w;
    tip.hidden = false;
    var x = this.at[0] * scale, y = this.at[1] * scale, tw = tip.offsetWidth, th = tip.offsetHeight, w = this.plotEl.clientWidth;
    var left = x + 16;
    if (left + tw > w) left = Math.max(0, x - 16 - tw);
    tip.style.left = Math.round(left) + 'px';
    tip.style.top = Math.round(Math.max(0, Math.min(y - th / 2, rect.height - th))) + 'px';
  };

  function setupSurfaces() {
    doc.querySelectorAll('figure.surface').forEach(function (fig) {
      try {
        var d = JSON.parse(fig.querySelector('.surface-data').textContent);
        if (d.shapes && d.shapes.length) new Surface(fig, d);
      } catch (err) {
        // A surface that cannot be enhanced keeps its static rendering.
        if (window.console) console.warn('qc: surface left static', err);
      }
    });
  }

  function start() {
    // Touching outside a chart closes its tooltip.
    doc.addEventListener('pointerdown', function (e) {
      charts.forEach(function (c) { if (!c.plotEl.contains(e.target)) c.hideTip(); });
    });

    doc.querySelectorAll('.table-wrap table').forEach(enhanceTable);
    doc.querySelectorAll('.table-wrap table').forEach(addExport);
    setupMonitors();
    doc.querySelectorAll('.commands').forEach(enhanceCommands);
    doc.querySelectorAll('.findings a.ts').forEach(bindTimestamp);
    setupTools();
    setupPalette();
    setupSurfaces();

    var figs = Array.prototype.slice.call(doc.querySelectorAll('figure.chart'));
    Promise.all(figs.map(function (fig) {
      return readData(fig).then(function (d) {
        charts.push(new Chart(fig, d));
      }).catch(function (err) {
        // A chart that cannot be enhanced keeps its static rendering.
        if (window.console) console.warn('qc: chart left static', err);
      });
    })).then(function () {
      // Keep page order: linked zoom and timestamps walk the list.
      charts.sort(function (a, b) { return figs.indexOf(a.fig) - figs.indexOf(b.fig); });
      watchCharts();
    });
  }

  function watchCharts() {
    var hint = doc.querySelector('.js-hint');
    if (hint && charts.length) hint.hidden = false;

    // Re-render charts at their new size; collapsed sections have no width
    // until opened.
    var pending = false;
    var rerender = function () {
      if (pending) return;
      pending = true;
      requestAnimationFrame(function () {
        pending = false;
        charts.forEach(function (c) {
          var w = Math.round(c.plotEl.clientWidth);
          if (w && w !== c.box.w) {
            c.render();
            c.hideTip();
          }
        });
      });
    };
    if ('ResizeObserver' in window) {
      var ro = new ResizeObserver(rerender);
      charts.forEach(function (c) { ro.observe(c.plotEl); });
    } else {
      window.addEventListener('resize', rerender);
    }
    doc.querySelectorAll('details.section').forEach(function (d) { d.addEventListener('toggle', rerender); });
  }

  if (doc.readyState === 'loading') doc.addEventListener('DOMContentLoaded', start);
  else start();
})();
