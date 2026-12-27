'use strict';

const $ = selector => document.querySelector(selector);
const q = $('#q'), list = $('#suggestions'), panel = $('#panel');
const tabs = [...document.querySelectorAll('#tabs button')];
const examples = [
  ['黑洞', '人工智能', 'GitHub', '太阳系'],
  ['Python', '故宫', '光合作用', '极光'],
  ['机器学习', '火星', 'NASA', '长城'],
  ['搜索引擎', 'Go 语言', '唐朝', '海洋']
];
let group = 0, searchCall, suggestCall, debounce, active = -1;

function node(tag, text, cls) {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  if (cls) el.className = cls;
  return el;
}

function action(text, fn) {
  const btn = node('button', text);
  btn.onclick = fn;
  return btn;
}

async function get(path, signal) {
  const r = await fetch(path, {signal});
  const data = await r.json();
  if (!r.ok) throw new Error(data.error || '请求失败');
  return data;
}

function setTheme(mode) {
  document.documentElement.dataset.theme = mode;
  $('#brand img').src = mode === 'dark' ? '/Vistrel-Wordmark-dark.svg' : '/Vistrel-Wordmark.svg';
  $('#theme use').setAttribute('href', mode === 'dark' ? '#sun' : '#moon');
  $('#theme').setAttribute('aria-label', mode === 'dark' ? '切换浅色模式' : '切换深色模式');
  window.dispatchEvent(new Event('paintscene'));
}
try { setTheme(localStorage.getItem('theme') || 'light'); } catch { setTheme('light'); }
$('#theme').onclick = () => {
  const next = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  setTheme(next);
  try { localStorage.setItem('theme', next); } catch { /* private browsing */ }
};

async function stats() {
  try {
    const info = await get('/api/stats');
    $('#explore').hidden = !info.catalog;
    const num = n => n.toLocaleString('zh-CN');
    $('#count').textContent = '已收录 ' + num(info.pages) + ' 页';
    $('#metrics').replaceChildren();
    for (const [key, n] of [
      ['收录页面', info.pages], ['网站主机', info.hosts], ['网络抓取', info.crawled],
      ['内置目录', info.catalog], ['本地导入', info.pages - info.crawled - info.catalog],
      ['链接关系', info.links], ['待抓取网址', info.pending]
    ]) $('#metrics').append(node('dt', key), node('dd', num(n)));
  } catch {
    $('#metrics').replaceChildren(node('dt', '暂时无法连接索引库'));
  }
}

function showPanel(guide) {
  hideSuggestions();
  $('#panelTitle').textContent = guide ? '搜索指南' : '索引概览';
  $('#tips').hidden = !guide;
  $('#info').hidden = guide;
  if (!guide) stats();
  panel.showModal();
}
$('#guide').onclick = () => showPanel(true);
$('#overview').onclick = () => showPanel(false);
$('#dismiss').onclick = () => panel.close();
panel.onclick = e => { if (e.target === panel) panel.close(); };
for (const btn of document.querySelectorAll('[data-example]')) {
  btn.onclick = () => { panel.close(); go(btn.dataset.example); };
}
function picks() {
  $('#picks').replaceChildren(...examples[group].map(text => action(text, () => go(text))));
}
$('#shuffle').onclick = () => { group = (group + 1) % examples.length; picks(); };

function hideSuggestions() {
  clearTimeout(debounce);
  suggestCall?.abort();
  active = -1;
  list.hidden = true;
  list.replaceChildren();
  q.setAttribute('aria-expanded', 'false');
  q.removeAttribute('aria-activedescendant');
}
function suggest() {
  hideSuggestions();
  $('#clear').hidden = !q.value;
  const text = q.value.trim();
  if (!text) return;
  debounce = setTimeout(async () => {
    const call = suggestCall = new AbortController();
    try {
      const titles = await get('/api/suggest?' + new URLSearchParams({q:text}), call.signal);
      if (!titles.length || call.signal.aborted || document.activeElement !== q) return;
      for (const [i, title] of titles.entries()) {
        const option = node('div');
        option.id = 'suggest-' + i;
        option.setAttribute('role','option');
        option.append($('.lens').cloneNode(true), node('span', title));
        option.onmousedown = e => e.preventDefault();
        option.onclick = () => go(title);
        list.append(option);
      }
      list.hidden = false;
      q.setAttribute('aria-expanded','true');
    } catch { /* Suggestions are optional. */ }
  }, 140);
}
q.addEventListener('input', e => { if (!e.isComposing) suggest(); });
q.addEventListener('compositionend', suggest);
q.addEventListener('blur', () => setTimeout(() => {
  if (document.activeElement !== q) hideSuggestions();
}, 120));
q.addEventListener('keydown', e => {
  if (e.isComposing) return;
  if (e.key === 'Escape') hideSuggestions();
  if (list.hidden) return;
  if (e.key === 'Enter' && active >= 0) {
    e.preventDefault();
    list.children[active].click();
  } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    const n = list.children.length;
    active = e.key === 'ArrowDown' ? (active + 1) % n : (active <= 0 ? n - 1 : active - 1);
    [...list.children].forEach((el,i) => el.setAttribute('aria-selected', String(i === active)));
    q.setAttribute('aria-activedescendant',list.children[active].id);
    list.children[active].scrollIntoView({block:'nearest'});
  }
});
document.addEventListener('keydown', e => {
  if (e.key === '/' && !panel.open && e.target !== q && !e.ctrlKey && !e.metaKey) {
    e.preventDefault(); q.focus(); q.select();
  }
});
$('#clear').onclick = () => { q.value = ''; suggest(); q.focus(); };
$('form').onsubmit = e => { e.preventDefault(); go(q.value); };
tabs.forEach(btn => btn.onclick = () => go(q.value, btn.dataset.kind));

function go(text, kind = 'all', page = 1) {
  if (!text.trim()) { q.focus(); return; }
  const params = new URLSearchParams({q:text.trim()});
  if (kind !== 'all') params.set('kind',kind);
  if (page > 1) params.set('page',page);
  history.pushState(null,'','/search?' + params);
  render();
}

// Never interpret crawled text or the query as HTML.
function highlight(el, text, words) {
  const escaped = (words || []).filter(Boolean).map(w => w.replace(/[.*+?^${}()|[\]\\]/g,'\\$&'));
  if (!escaped.length) { el.textContent = text; return; }
  const chunks = text.split(new RegExp('(' + escaped.join('|') + ')','giu'));
  chunks.forEach((part,i) => el.append(i % 2 ? node('mark',part) : document.createTextNode(part)));
}
function result(item, words, featured) {
  const article = node('article');
  const a = node('a');
  const u = new URL(item.url);
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return article;
  a.href = u.href;
  a.rel = 'noreferrer';
  const origin = node('div',undefined,'origin');
  const host = item.host.replace(/^www\./,'');
  let path = u.pathname;
  try { path = decodeURIComponent(path); } catch { /* display escaped URL */ }
  const crumbs = [host, ...path.split('/').filter(Boolean)].join('  ›  ');
  origin.append(node('span',host[0].toUpperCase(),'monogram'),node('span',crumbs,'address'));
  const label = node('span', {catalog:'内置目录',crawl:'网页抓取',import:'本地导入'}[item.source], 'source');
  if (item.source === 'crawl') label.title = '收录于 ' + new Date(item.updated * 1000).toLocaleString('zh-CN');
  origin.append(label);
  a.append(origin,node('h2',item.title));
  article.append(a);
  if (item.snippet) {
    const p = node('p');
    highlight(p,item.snippet,words);
    article.append(p);
  }
  if (featured && item.kind === 'knowledge') article.classList.add('feature');
  return article;
}
async function render() {
  searchCall?.abort();
  hideSuggestions();
  q.blur();
  const params = new URLSearchParams(location.search);
  const text = (params.get('q') || '').trim();
  const kind = params.get('kind') || 'all';
  const page = Math.max(1, parseInt(params.get('page'),10) || 1);
  q.value = text;
  $('#clear').hidden = !text;
  document.title = text ? text + ' · Vistrel' : 'Vistrel 搜索';
  document.body.classList.toggle('searching',Boolean(text));
  $('#listing').hidden = !text;
  scrollTo(0,0);
  if (!text) { window.dispatchEvent(new Event('paintscene')); return; }
  tabs.forEach(b => b.setAttribute('aria-current',String(kind === b.dataset.kind)));
  const out = $('#results'), status = $('#status'), pager = $('#pages');
  out.replaceChildren();
  pager.replaceChildren();
  status.textContent = '正在检索…';
  const call = searchCall = new AbortController();
  try {
    const data = await get('/api/search?' + new URLSearchParams({q:text,kind,page}),call.signal);
    if (call.signal.aborted) return;
    status.textContent = '找到 ' + data.total.toLocaleString('zh-CN') + ' 条结果  ·  用时 ' + data.ms.toFixed(1) + ' 毫秒';
    if (!data.items.length) {
      out.append(node('h2',page > 1 ? '这一页没有更多结果' : '当前索引里没有匹配的内容'));
      if (page > 1 || kind !== 'all') out.append(action('查看全部结果', () => go(text)));
      else out.append(node('p','请尝试更短的关键词，或去掉部分限定条件。Vistrel 只搜索已经收录的网页。'),action('查看搜索指南', () => showPanel(true)));
      return;
    }
    data.items.forEach((item,i) => out.append(result(item,data.highlights,i === 0 && page === 1)));
    const totalPages = Math.ceil(data.total / data.size);
    if (totalPages <= 1) return;
    const add = (label,n) => {
      const btn = action(label, () => go(text,kind,n));
      if (page === n) btn.setAttribute('aria-current','page');
      pager.append(btn);
    };
    if (page > 1) add('上一页', page-1);
    const first = Math.max(1,Math.min(totalPages-4,page-2));
    for (let i=first;i<=Math.min(first+4,totalPages);i++) add(i,i);
    if (page < totalPages) add('下一页',page+1);
  } catch (err) {
    if (!call.signal.aborted) {
      status.textContent = err.message || '搜索服务暂时不可用';
      out.append(action('重新搜索',render));
    }
  }
}
window.addEventListener('popstate', render);
picks();
stats();
render();
