const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// The header navigation shared by the map, store and products pages.
const read = name => fs.readFileSync(path.join(__dirname, '..', name), 'utf8');

class Element {
    constructor(children = []) {
        this.attributes = new Map();
        this.listeners = {};
        this.children = children;
    }
    setAttribute(name, value) { this.attributes.set(name, String(value)); }
    getAttribute(name) { return this.attributes.get(name) ?? null; }
    addEventListener(type, handler) { this.listeners[type] = handler; }
    contains(target) { return target === this || this.children.includes(target); }
    focus() { this.focused = true; }
}

function siteNav() {
    const link = new Element();
    link.closest = selector => (selector === 'a' ? link : null);
    const toggle = new Element();
    toggle.setAttribute('aria-expanded', 'false');
    const menu = new Element([link]);
    const elements = { 'nav-toggle': toggle, 'site-nav-menu': menu };
    const documentListeners = {};
    const context = vm.createContext({
        console: { log() {}, error() {}, warn() {} },
        URLSearchParams,
        document: {
            getElementById: id => elements[id] || null,
            addEventListener(type, handler) { documentListeners[type] = handler; }
        }
    });
    vm.runInContext(read('common.js'), context, { filename: 'common.js' });
    vm.runInContext('setupSiteNav()', context);
    return { toggle, menu, link, documentListeners, open: () => toggle.getAttribute('aria-expanded') === 'true' };
}

test('the menu button opens and closes the menu', () => {
    const nav = siteNav();
    nav.toggle.listeners.click();
    assert.equal(nav.open(), true);
    nav.toggle.listeners.click();
    assert.equal(nav.open(), false);
});

test('Escape, an outside click or choosing a link closes the menu', () => {
    const nav = siteNav();
    nav.toggle.listeners.click();
    nav.documentListeners.keydown({ key: 'Escape' });
    assert.equal(nav.open(), false);
    assert.equal(nav.toggle.focused, true);

    nav.toggle.listeners.click();
    nav.documentListeners.click({ target: nav.link });
    assert.equal(nav.open(), true, 'a click inside the menu is not an outside click');
    nav.documentListeners.click({ target: new Element() });
    assert.equal(nav.open(), false);

    nav.toggle.listeners.click();
    nav.menu.listeners.click({ target: nav.link });
    assert.equal(nav.open(), false);
});

test('pages without the nav markup are left alone', () => {
    const context = vm.createContext({ document: { getElementById: () => null, addEventListener() { throw new Error('no'); } } });
    vm.runInContext(read('common.js'), context);
    assert.doesNotThrow(() => vm.runInContext('setupSiteNav()', context));
});

test('every page has the same nav links and loads its stylesheet', () => {
    for (const [page, current] of [['index.html', 'map'], ['store.html', null], ['products.html', 'products']]) {
        const html = read(page);
        assert.match(html, /<link rel="stylesheet" href="site-nav.css">/, page);
        assert.match(html, /<button type="button" id="nav-toggle" aria-expanded="false" aria-controls="site-nav-menu"/, page);
        for (const [id, href] of [['map', 'index.html?view=map'], ['list', 'index.html?view=list'], ['products', 'products.html']]) {
            assert.match(html, new RegExp(`<a id="nav-${id}" href="${href.replace(/[.?]/g, '\\$&')}"`), `${page} ${id}`);
        }
        const currentLinks = [...html.matchAll(/id="nav-([a-z]+)"[^>]*aria-current="page"/g)].map(m => m[1]);
        assert.deepEqual(currentLinks, current ? [current] : [], page);
        assert.doesNotMatch(html, /back-link|products-link/, page);
    }
});
