// Full-bleed contract: on a full-bleed module this script adds class
// "sm-fullbleed" to <html> and defines --sm-safe-corner on :root (the size of
// the top-left square holding the floating menu button, 44px). The module must
// keep that square free of content, e.g.
//   html.sm-fullbleed #hdr { left: calc(20px + var(--sm-safe-corner, 0px)); }
// and must still look right when the variable is undefined (use a 0px fallback).
(function () {
  'use strict';
  var link = document.createElement('link');
  link.rel = 'stylesheet';
  link.href = '/_shell/nav.css';
  document.head.appendChild(link);

  function activeId(items) {
    var path = location.pathname, best = 'home', bestLen = 0;
    items.forEach(function (it) {
      if (it.id === 'home') return;
      if (path.indexOf(it.base) === 0 || path + '/' === it.base) {
        if (it.base.length > bestLen) { best = it.id; bestLen = it.base.length; }
      }
    });
    if (path === '/modules') best = 'gear';
    return best;
  }

  function mk(href, text, active) {
    var a = document.createElement('a');
    a.href = href;
    a.textContent = text;
    if (active) a.className = 'active';
    return a;
  }

  function render(items) {
    var cur = activeId(items);
    var curItem = items.filter(function (i) { return i.id === cur; })[0];
    var links = items.map(function (it) { return [it.base, it.title, it.id === cur]; });
    links.push(['/modules', '⚙', cur === 'gear']);

    if (curItem && curItem.full_bleed) {
      document.documentElement.classList.add('sm-fullbleed');
      document.documentElement.style.setProperty('--sm-safe-corner', '44px'); // fab 32px + 6px margin each side
      var fab = document.createElement('button');
      fab.id = 'sm-fab';
      fab.textContent = '☰';
      fab.title = 'Menu';
      var menu = document.createElement('div');
      menu.id = 'sm-menu';
      links.forEach(function (l) { menu.appendChild(mk(l[0], l[1], l[2])); });
      fab.addEventListener('click', function () { menu.classList.toggle('open'); });
      document.body.appendChild(fab);
      document.body.appendChild(menu);
      return;
    }

    var bar = document.createElement('div');
    bar.id = 'sm-nav';
    var brand = document.createElement('span');
    brand.className = 'sm-brand';
    brand.textContent = 'SPACEMOLT';
    bar.appendChild(brand);
    links.forEach(function (l, i) {
      var a = mk(l[0], l[1], l[2]);
      if (i === links.length - 1) a.className += ' sm-gear';
      bar.appendChild(a);
    });
    document.body.insertBefore(bar, document.body.firstChild);
    document.body.style.paddingTop = '34px';
  }

  function go() {
    fetch('/_shell/nav.json').then(function (r) { return r.json(); }).then(render).catch(function () {});
  }
  if (document.body) go(); else document.addEventListener('DOMContentLoaded', go);
})();
