// Applies the saved appearance and the language before the first paint (docs/DESIGN.md §3, §11), so there is no flash
// and no inline script. Keep in sync with the UI package's theme and language rule (its detectLang and matchLang) and
// with src/lib/lang.ts (its test runs this file). The languages on offer come from index.html: the meta tag
// fh-languages (src/lib/languages.ts, written by vite.config.ts) and, in a build that is not the production one,
// fh-languages-dev with all of them, used when localStorage fh.languages is "all".
(function () {
  var pref = 'dark';
  var saved = '';
  var all = false;
  try {
    pref = window.localStorage.getItem('fh.theme') || 'dark';
    saved = window.localStorage.getItem('fh.lang') || '';
    all = window.localStorage.getItem('fh.languages') === 'all';
  } catch (e) {
    pref = 'dark';
  }
  var dark = true;
  if (pref === 'light') {
    dark = false;
  } else if (pref === 'system' && window.matchMedia) {
    dark = window.matchMedia('(prefers-color-scheme: dark)').matches;
  }
  var root = document.documentElement;
  root.setAttribute('data-theme', dark ? 'dark' : 'light');

  function metaList(name) {
    var tag = document.querySelector('meta[name="' + name + '"]');
    var content = tag && tag.getAttribute('content');
    return content ? content.split(',') : [];
  }
  var offered = (all && metaList('fh-languages-dev')) || [];
  if (offered.length === 0) {
    offered = metaList('fh-languages');
  }
  if (offered.length === 0) {
    offered = ['ru', 'en'];
  }
  function offers(code) {
    return offered.indexOf(code) >= 0;
  }
  function pick(code) {
    return offers(code) ? code : undefined;
  }
  // matchLang of the package: one browser language tag to an offered language.
  function match(tag) {
    var parts = String(tag).trim().replace(/_/g, '-').toLowerCase().split('-');
    var rest = parts.slice(1);
    switch (parts[0]) {
      case 'zh':
        return pick(rest.indexOf('hans') < 0 && (rest.indexOf('hant') >= 0 || rest.indexOf('tw') >= 0 || rest.indexOf('hk') >= 0 || rest.indexOf('mo') >= 0) ? 'zh-Hant' : 'zh-Hans');
      case 'pt':
        return pick('pt-BR');
      case 'uk':
        return pick('uk') || pick('ru');
      case 'be':
        return pick('ru');
      default:
        return pick(parts[0]);
    }
  }
  var list = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language];
  var seen = 0;
  var english = 0;
  var tags = [];
  var russian = false;
  for (var i = 0; i < list.length; i++) {
    if (!list[i]) {
      continue;
    }
    seen++;
    if (/^en\b/i.test(list[i])) {
      english++;
    }
    if (/^(ru|uk|be)\b/i.test(list[i])) {
      russian = true;
    }
    tags.push(list[i]);
  }
  var lang;
  if (saved && offers(saved)) {
    lang = saved;
  } else if (offers('ru') && seen > 0 && english === seen && navigator.standalone === true) {
    // src/lib/lang.ts pickLanguage: an iPhone home-screen app that reports only English: WebKit does it whatever the
    // phone speaks, and Russian is the hub's own language.
    lang = 'ru';
  } else if (offered.length === 2 && offers('ru') && offers('en')) {
    // The default pair: Russian for ru, uk or be anywhere in the list, English otherwise.
    lang = russian ? 'ru' : 'en';
  } else {
    for (var j = 0; j < tags.length && !lang; j++) {
      lang = match(tags[j]);
    }
    if (!lang) {
      lang = offers('en') ? 'en' : offered[0];
    }
  }
  root.setAttribute('lang', lang);
  root.setAttribute('dir', lang === 'ar' ? 'rtl' : 'ltr');
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', dark ? '#000000' : '#F2F2F7');
  }
})();
