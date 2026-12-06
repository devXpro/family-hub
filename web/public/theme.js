// Applies the saved appearance and language before the first paint (docs/DESIGN.md §3, §11), so there is no flash
// and no inline script. Keep in sync with the UI package's theme and with src/lib/lang.ts (its test runs this file).
(function () {
  var pref = 'dark';
  var lang = '';
  try {
    pref = window.localStorage.getItem('fh.theme') || 'dark';
    lang = window.localStorage.getItem('fh.lang') || '';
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
  if (lang !== 'ru' && lang !== 'en') {
    // src/lib/lang.ts pickLanguage: Russian for ru/uk/be, English otherwise, but Russian for an iPhone home-screen app
    // that reports only English (WebKit does whatever the phone speaks).
    var list = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language];
    var seen = 0;
    var english = 0;
    lang = 'en';
    for (var i = 0; i < list.length; i++) {
      if (!list[i]) {
        continue;
      }
      seen++;
      if (/^(ru|uk|be)\b/i.test(list[i])) {
        lang = 'ru';
      }
      if (/^en\b/i.test(list[i])) {
        english++;
      }
    }
    if (lang === 'en' && seen > 0 && english === seen && navigator.standalone === true) {
      lang = 'ru';
    }
  }
  root.setAttribute('lang', lang);
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', dark ? '#000000' : '#F2F2F7');
  }
})();
