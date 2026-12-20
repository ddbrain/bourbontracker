const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// Exercise store.js (with common.js) without a browser or third-party packages.
const read = name => fs.readFileSync(path.join(__dirname, '..', name), 'utf8');
const script = read('common.js') + '\n' + read('store.js');
const html = read('store.html');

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
    }
    set innerHTML(value) { throw new Error('innerHTML must not be used'); }
    get innerHTML() { return ''; }
    appendChild(child) { this.children.push(child); return child; }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    setAttribute(name, value) { this.attributes.set(name, String(value)); }
    getAttribute(name) { return this.attributes.get(name) ?? null; }
    removeAttribute(name) { this.attributes.delete(name); }
    addEventListener(type, handler) { this.listeners[type] = handler; }
    focus() { this.focused = true; }
}

function storePage(search, routes) {
    const elements = new Map();
    const el = id => {
        if (!elements.has(id)) elements.set(id, new Element());
        return elements.get(id);
    };
    const requests = [];
    const fetch = async (url, options = {}) => {
        requests.push({ url, options });
        const route = routes[url];
        if (!route) return { ok: false, status: 404, json: async () => { throw new Error('not json'); } };
        const [status, body] = await (typeof route === 'function' ? route(options) : route);
        return { ok: status >= 200 && status < 300, status, json: async () => body };
    };
    const context = vm.createContext({
        console: { log() {}, error() {}, warn() {} },
        URLSearchParams, URL, Intl, fetch, setInterval, clearInterval, setTimeout, clearTimeout,
        window: { location: { search } },
        document: { getElementById: el, createElement: tag => new Element(tag), addEventListener() {}, title: '' }
    });
    vm.runInContext(script, context, { filename: 'store.js' });
    const run = source => vm.runInContext(source, context);
    return { run, el, requests, context };
}

const item = (store, code, name, quantity, extra = {}) => ({
    'bt.state': 'VA', 'bt.storeId': store, 'bt.productId': code, 'bt.productName': name,
    'bt.quantity': quantity, 'geo.location': { lat: 37.5, lon: -77.4 }, '@timestamp': '2026-12-19T12:00:00Z', ...extra
});
const status = [200, { refresh: true, requestsPerStore: 3, delay: '1s', cooldownSeconds: 60 }];
const products = [200, [{ code: '016850', name: "Blanton's", price: 82.99, rare: true, size: '750ml', category: 'AMERICAN WHISKEY' }]];
const names = page => page.el('store-body').children.map(row => String(row.children[0].textContent));

test('store links are validated before anything loads', () => {
    const page = storePage('', {});
    for (const [search, ok] of [
        ['?state=VA&id=32', true],
        ['?id=32', true],
        ['?state=NC&id=7200%20Sandy%20Fork%20Rd.%20Raleigh%2C%20NC%2027609', true],
        ['?state=VA&id=32abc', false],
        ['?state=VA&id=', false],
        ['?state=TX&id=32', false],
        [`?state=NC&id=${'x'.repeat(121)}`, false]
    ]) {
        assert.equal(page.run(`readStoreParams(${JSON.stringify(search)})`), ok, search);
    }
    const bad = storePage('?state=VA&id=../../etc', {});
    bad.run('startStorePage()');
    assert.equal(String(bad.el('store-title').textContent), 'Store not found');
    assert.equal(bad.requests.length, 0, 'an invalid link makes no requests');
});

test('with the local server, the page loads one store via the API and can refresh it', async () => {
    const page = storePage('?state=VA&id=32', {
        '/api/status': status,
        '/api/va/stores/32': [200, { storeId: '32', items: [
            item('32', '016850', "Blanton's", 2),
            item('32', '000001', '<img src=x onerror=alert(1)>', 7, { 'bt.price': 'NaN' }),
            item('33', '000002', 'Other store', 5),
            item('32', '000003', 'Sold out', 0)
        ] }],
        'products.json': products,
        '/api/va/stores/32/refresh': options => {
            assert.equal(options.method, 'POST');
            assert.equal(options.headers['Content-Type'], 'application/json');
            return [200, { storeId: '32', refreshedAt: '2026-12-20T15:00:00Z', items: [item('32', '000004', 'Fresh Bottle', 3)] }];
        }
    });
    page.run('startStorePage()');
    await page.run('loadStore()');
    assert.ok(!page.requests.some(r => r.url.startsWith('inventory-va')), 'the full file is not downloaded');
    assert.deepEqual(names(page), ['<img src=x onerror=alert(1)>', "Blanton's"].sort((a, b) => a.localeCompare(b)));
    assert.equal(page.el('refresh-button').hidden, false);
    assert.equal(page.el('refresh-help').hidden, true);
    assert.equal(String(page.el('summary-products').textContent), '2');
    assert.equal(String(page.el('summary-bottles').textContent), '9');
    assert.equal(String(page.el('summary-rare').textContent), '1', 'rare comes from products.json');
    const blanton = page.el('store-body').children.find(row => String(row.children[0].textContent) === "Blanton's");
    assert.equal(String(blanton.children[3].textContent), '$82.99');
    assert.equal(String(blanton.children[1].textContent), 'American Whiskey');
    const links = page.el('store-links').children;
    assert.deepEqual(links.map(a => a.href), [
        'https://www.abc.virginia.gov/stores/32',
        'https://www.google.com/maps/dir/?api=1&destination=37.5,-77.4'
    ]);

    page.el('store-rare').listeners.change({ target: { checked: true } });
    assert.deepEqual(names(page), ["Blanton's"]);
    page.el('store-rare').listeners.change({ target: { checked: false } });
    page.el('store-sort').listeners.change({ target: { value: 'quantity' } });
    assert.equal(names(page)[0], '<img src=x onerror=alert(1)>');
    page.el('store-search').listeners.input({ target: { value: 'blan' } });
    assert.deepEqual(names(page), ["Blanton's"]);
    page.el('store-search').listeners.input({ target: { value: '' } });

    await page.run('refreshStore()');
    assert.deepEqual(names(page), ['Fresh Bottle']);
    assert.match(String(page.el('store-status').textContent), /^Updated from VA ABC at .+: 1 product in stock\.$/);
    assert.equal(page.el('refresh-button').disabled, false);
});

test('refresh errors from the server are shown as text', async () => {
    const page = storePage('?state=VA&id=32', {
        '/api/status': status,
        '/api/va/stores/32': [200, { items: [item('32', '016850', "Blanton's", 2)] }],
        '/api/va/stores/32/refresh': [429, { error: 'Store 32 was refreshed recently. Try again in 42 seconds.' }]
    });
    page.run('readStoreParams(window.location.search)');
    await page.run('loadStore()');
    await page.run('refreshStore()');
    assert.equal(String(page.el('store-status').textContent), 'Refresh failed: Store 32 was refreshed recently. Try again in 42 seconds.');
    assert.equal(page.el('store-status').className, 'status-error');
    assert.deepEqual(names(page), ["Blanton's"], 'the saved items stay');
});

test('without the local server, the page reads the inventory file and hides refresh', async () => {
    const page = storePage('?state=NC&id=7200 Sandy Fork Rd.', {
        'inventory-nc.json': [200, [
            { ...item('7200 Sandy Fork Rd.', 'wake-1', 'Weller 12', 1), 'bt.state': 'NC', 'bt.county': 'Wake', 'bt.storeurl': 'javascript:alert(1)' },
            { ...item('Other', 'wake-2', 'Elsewhere', 1), 'bt.state': 'NC' }
        ]]
    });
    page.run('readStoreParams(window.location.search)');
    await page.run('loadStore()');
    assert.deepEqual(names(page), ['Weller 12']);
    assert.equal(page.el('refresh-button').hidden, true);
    assert.equal(page.el('refresh-help').hidden, true, 'refresh help is only for VA');
    assert.equal(String(page.el('store-subtitle').textContent), 'Wake County, North Carolina (Wake ABC)');
    assert.deepEqual(page.el('store-links').children.map(a => String(a.textContent)), ['Directions'], 'javascript: URLs are not linked');
    assert.ok(!page.requests.some(r => r.url === 'products.json'), 'NC does not load the VA catalog');

    const va = storePage('?state=VA&id=32', { 'inventory-va.json': [200, [item('32', '016850', "Blanton's", 2)]] });
    va.run('readStoreParams(window.location.search)');
    await va.run('loadStore()');
    assert.equal(va.el('refresh-button').hidden, true);
    assert.equal(va.el('refresh-help').hidden, false);
});

test('store.html has no inline scripts or event handler attributes', () => {
    assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)[^>]*>/i);
    assert.doesNotMatch(html, /\son[a-z]+\s*=/i);
    assert.match(html, /script-src 'self';/);
    assert.match(html, /connect-src 'self';/);
});

test('the refresh overlay shows request progress, then the result', async () => {
    let finish;
    const pending = new Promise(resolve => { finish = resolve; });
    let progress = { active: true, store: '32', phase: 'requesting', requests: 4, total: 10, retries: 1, started: new Date(Date.now() - 7000).toISOString() };
    const page = storePage('?state=VA&id=32', {
        '/api/status': [200, { refresh: true, requestsPerStore: 10, delay: '1s-3s', delayAverageMs: 2000 }],
        '/api/va/stores/32': [200, { items: [item('32', '016850', "Blanton's", 2)] }],
        '/api/refresh/progress': () => [200, progress],
        '/api/va/stores/32/refresh': () => pending
    });
    page.run('readStoreParams(window.location.search)');
    await page.run('loadStore()');
    const refreshing = page.run('refreshStore()');
    const overlay = page.el('refresh-overlay');
    assert.equal(overlay.hidden, false);
    assert.equal(String(page.el('overlay-title').textContent), 'Refreshing Store #32');
    assert.equal(String(page.el('overlay-step').textContent), 'Connecting to VA ABC…');
    assert.equal(page.el('refresh-button').disabled, true);

    await page.run('pollRefreshProgress()');
    assert.equal(String(page.el('overlay-step').textContent), 'Sending request 4 of 10 to VA ABC');
    assert.equal(page.el('overlay-bar').getAttribute('aria-valuenow'), '33');
    assert.equal(page.el('overlay-fill').style.width, '33%');
    assert.match(String(page.el('overlay-time').textContent), /^\d+ s elapsed · about 13 s left$/);
    assert.match(String(page.el('overlay-note').textContent), /retrying with a longer wait \(1 retry so far\)/);

    progress = { ...progress, store: '99', requests: 9 };
    assert.equal(await page.run('pollRefreshProgress()'), null, "another store's progress is ignored");
    assert.equal(String(page.el('overlay-step').textContent), 'Sending request 4 of 10 to VA ABC');

    progress = { ...progress, store: '32', phase: 'saving' };
    await page.run('pollRefreshProgress()');
    assert.equal(String(page.el('overlay-step').textContent), 'Saving to inventory-va.json…');
    assert.equal(String(page.el('overlay-time').textContent).includes('left'), false);

    finish([200, { items: [item('32', '000004', 'Fresh Bottle', 3)] }]);
    await refreshing;
    assert.equal(overlay.className, 'overlay-done');
    assert.equal(String(page.el('overlay-icon').textContent), '✓');
    assert.equal(String(page.el('overlay-title').textContent), 'Store #32 updated');
    assert.equal(String(page.el('overlay-step').textContent), '1 product in stock');
    assert.match(String(page.el('overlay-time').textContent), /^Finished in \d+ s$/);
    assert.equal(page.el('overlay-close').hidden, true, 'success closes by itself');
    page.run('hideOverlay()');
    assert.equal(overlay.hidden, true);
    assert.equal(page.run('overlayTimers.length'), 0, 'no timers keep running');
});

test('a failed refresh keeps the overlay open with the error until Close', async () => {
    const page = storePage('?state=VA&id=32', {
        '/api/status': status,
        '/api/va/stores/32': [200, { items: [] }],
        '/api/va/stores/32/refresh': [502, { error: '<b>VA ABC</b> did not answer' }]
    });
    page.run('readStoreParams(window.location.search)');
    await page.run('loadStore()');
    await page.run('refreshStore()');
    assert.equal(page.el('refresh-overlay').hidden, false);
    assert.equal(page.el('refresh-overlay').className, 'overlay-failed');
    assert.equal(String(page.el('overlay-title').textContent), 'Refresh failed');
    assert.equal(String(page.el('overlay-step').textContent), '<b>VA ABC</b> did not answer');
    assert.match(String(page.el('overlay-time').textContent), /^Stopped after \d+ s$/);
    assert.equal(String(page.el('overlay-note').textContent), 'The saved inventory was not changed.');
    assert.equal(page.el('overlay-close').hidden, false);
    assert.equal(page.el('overlay-close').focused, true);
    assert.equal(page.run('overlayTimers.length'), 0);
    page.run('hideOverlay()');
    assert.equal(page.el('refresh-overlay').hidden, true);
});
