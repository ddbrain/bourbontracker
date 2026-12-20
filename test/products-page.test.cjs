const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// Exercise products.js (with common.js) without a browser or third-party packages.
const read = name => fs.readFileSync(path.join(__dirname, '..', name), 'utf8');
const script = read('common.js') + '\n' + read('products.js');
const html = read('products.html');

class Element {
    constructor(tagName = 'div') {
        this.tagName = tagName.toUpperCase();
        this.children = [];
        this.attributes = new Map();
        this.listeners = {};
        this.style = {};
        this.textContent = '';
        this.className = '';
        this.hidden = false;
        this.value = '';
        this.removed = false;
    }
    set innerHTML(value) { throw new Error('innerHTML must not be used'); }
    get innerHTML() { return ''; }
    appendChild(child) { this.children.push(child); return child; }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    setAttribute(name, value) { this.attributes.set(name, String(value)); }
    getAttribute(name) { return this.attributes.get(name) ?? null; }
    addEventListener(type, handler) { this.listeners[type] = handler; }
    remove() { this.removed = true; }
    querySelectorAll(selector) {
        const tag = selector.toUpperCase();
        return this.children.flatMap(child => [...(child.tagName === tag ? [child] : []), ...child.querySelectorAll(selector)]);
    }
}

function productsPage(routes) {
    const elements = new Map();
    const el = id => {
        if (!elements.has(id)) elements.set(id, new Element());
        return elements.get(id);
    };
    const requests = [];
    const fetch = async (url, options = {}) => {
        requests.push({ url, options });
        const route = routes[`${options.method || 'GET'} ${url}`] || routes[url];
        if (!route) return { ok: false, status: 404, json: async () => { throw new Error('not json'); } };
        const [status, body] = typeof route === 'function' ? route(options) : route;
        return { ok: status >= 200 && status < 300, status, json: async () => body };
    };
    const context = vm.createContext({
        console: { log() {}, error() {}, warn() {} },
        URLSearchParams, URL, Intl, fetch, setTimeout, clearTimeout,
        window: { location: { search: '' } },
        document: { getElementById: el, createElement: tag => new Element(tag), addEventListener() {} }
    });
    vm.runInContext(script, context, { filename: 'products.js' });
    return { run: source => vm.runInContext(source, context), el, requests };
}

const catalog = [
    { code: '018006', name: 'Buffalo Trace Bourbon', size: '750ml', category: 'AMERICAN WHISKEY', price: 28.99 },
    { code: '016850', name: "Blanton's", size: '750ml', category: 'AMERICAN WHISKEY', price: 82.99, rare: true },
    { code: '004084', name: '<img src=x onerror=alert(1)>', size: '1.75L', category: 'SCOTCH WHISKY', price: 66.99 },
    { code: '000612', name: 'Old Forester Birthday', status: 'retired', retired_on: '2026-12-01', rare: true },
    { code: 'bad', name: 'not a code' }
];
const rows = page => page.el('products-body').children;
const codes = page => rows(page).map(row => String(row.children[0].textContent));

test('the products page lists, filters and sorts products', async () => {
    const page = productsPage({ '/api/products': [200, { products: catalog, priceList: { quarter: 'Q4 2026' } }] });
    page.run('startProductsPage()');
    await page.run('loadProducts()');
    assert.equal(String(page.el('count-total').textContent), '4', 'malformed entries are dropped');
    assert.equal(String(page.el('count-active').textContent), '3');
    assert.equal(String(page.el('count-retired').textContent), '1');
    assert.equal(String(page.el('count-rare').textContent), '1');
    assert.deepEqual(codes(page), ['004084', '016850', '018006'], 'tracked only, by name');
    assert.equal(rows(page)[0].children[1].innerHTML, '', 'names are text');
    assert.equal(page.el('add-section').hidden, false);
    assert.equal(String(page.el('add-quarter').textContent), 'from the Q4 2026 price list');

    const set = (id, value) => page.el(id).listeners.change({ target: { value } });
    set('filter-rare', 'rare');
    assert.deepEqual(codes(page), ['016850']);
    set('filter-status', 'all');
    assert.deepEqual(codes(page), ['016850', '000612']);
    assert.equal(rows(page)[1].className, 'retired-row');
    set('filter-rare', 'all');
    set('filter-sort', 'price-desc');
    assert.deepEqual(codes(page), ['016850', '004084', '018006', '000612']);
    set('filter-size', '1.75L');
    assert.deepEqual(codes(page), ['004084']);
    assert.deepEqual(page.el('filter-size').children.map(o => o.value), ['all', '750ml', '1.75L']);
});

test('toggles and retire buttons save through the API, and failures are shown', async () => {
    let fail = false;
    const page = productsPage({
        '/api/products': [200, { products: catalog }],
        '/api/products/018006': options => {
            assert.equal(options.method, 'PATCH');
            assert.equal(options.headers['Content-Type'], 'application/json');
            if (fail) return [500, { error: 'products.json could not be saved' }];
            return [200, { ...catalog[0], ...JSON.parse(options.body) }];
        }
    });
    await page.run('loadProducts()');
    const buffalo = () => rows(page).find(row => String(row.children[0].textContent) === '018006');
    const rare = buffalo().children[5].children[0];
    assert.equal(rare.checked, false);
    rare.checked = true;
    await rare.listeners.change();
    assert.equal(page.requests.at(-1).options.body, '{"rare":true}');
    assert.equal(buffalo().children[5].children[0].checked, true);
    assert.equal(String(page.el('products-status').textContent), 'Saved Buffalo Trace Bourbon (018006).');

    fail = true;
    const keep = buffalo().children[6].children[0];
    keep.checked = true;
    await keep.listeners.change();
    assert.equal(String(page.el('products-status').textContent), 'Not saved: products.json could not be saved');
    assert.equal(buffalo().children[6].children[0].checked, false, 'the row shows the saved state again');

    fail = false;
    const retire = buffalo().children[7].children[0];
    assert.equal(String(retire.textContent), 'Retire');
    await retire.listeners.click();
    assert.equal(page.requests.at(-1).options.body, '{"retired":true}');
});

test('adding a bottle from the price list', async () => {
    const page = productsPage({
        'GET /api/products': [200, { products: catalog, priceList: { quarter: 'Q4 2026' } }],
        '/api/pricelist?q=tawny': [200, { total: 1, items: [
            { code: '016523', name: 'Angels Envy Bourbon Single Tawny Barrel', size: '750ml', price: 129.99 },
            { code: '<x>', name: 'bad code' }
        ] }],
        'POST /api/products': options => [201, { code: '016523', name: 'Angels Envy Bourbon Single Tawny Barrel',
            size: '750ml', price: 129.99, rare: JSON.parse(options.body).rare }]
    });
    await page.run('loadProducts()');
    page.el('add-search').value = 'tawny';
    await page.run("searchPriceList('tawny')");
    const results = page.el('add-results').children;
    assert.equal(results.length, 1, 'malformed results are dropped');
    assert.equal(String(results[0].children[0].children[0].textContent), '016523 · 750ml · $129.99');

    await results[0].children[2].listeners.click(); // "Add as rare"
    const post = page.requests.at(-1);
    assert.equal(post.options.method, 'POST');
    assert.equal(post.options.headers['Content-Type'], 'application/json');
    assert.deepEqual(JSON.parse(post.options.body), { code: '016523', rare: true });
    assert.equal(results[0].removed, true);
    assert.equal(String(page.el('products-status').textContent),
        'Added Angels Envy Bourbon Single Tawny Barrel (016523) as rare. It is included from the next pull.');
    assert.equal(String(page.el('count-total').textContent), '5');
    assert.equal(String(page.el('count-rare').textContent), '2');
});

test('without the server the page is read-only', async () => {
    const page = productsPage({ 'products.json': [200, catalog] });
    await page.run('loadProducts()');
    assert.equal(String(page.el('count-total').textContent), '4');
    assert.equal(page.el('add-section').hidden, true);
    assert.equal(rows(page)[0].children[5].children[0].disabled, true);
    assert.equal(rows(page)[0].children[7].children[0].disabled, true);
    assert.match(String(page.el('products-status').textContent), /^Read-only: start the local server/);
});

test('products.html has no inline scripts or event handler attributes', () => {
    assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)[^>]*>/i);
    assert.doesNotMatch(html, /\son[a-z]+\s*=/i);
    assert.match(html, /script-src 'self';/);
    assert.match(html, /connect-src 'self';/);
});
