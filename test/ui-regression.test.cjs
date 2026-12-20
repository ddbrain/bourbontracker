const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// Exercise the shipped application script without a browser or third-party packages.
const common = fs.readFileSync(path.join(__dirname, '..', 'common.js'), 'utf8');
const script = common + '\n' + fs.readFileSync(path.join(__dirname, '..', 'app.js'), 'utf8');
assert.ok(script.includes('function loadInventory'), 'app.js contains the inventory application');
const html = fs.readFileSync(path.join(__dirname, '..', 'index.html'), 'utf8');

class Element {
    constructor(tagName = 'div') {
        this.tagName = tagName.toUpperCase();
        this.style = {};
        this.dataset = {};
        this.attributes = new Map();
        this.children = [];
        this.value = '';
        this.hidden = false;
        this.className = '';
        this.classList = { add() {}, remove() {}, toggle() {} };
        this.textContent = '';
    }
    set innerHTML(value) { this.children = []; this._html = value; }
    get innerHTML() { return this._html || ''; }
    appendChild(child) { this.children.push(child); return child; }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    setAttribute(name, value) { this.attributes.set(name, String(value)); }
    getAttribute(name) { return this.attributes.get(name) ?? null; }
    hasAttribute(name) { return this.attributes.has(name); }
    removeAttribute(name) { this.attributes.delete(name); }
    addEventListener() {}
    contains(target) { return target === this || this.children.some(child => child.contains?.(target)); }
    focus() {}
    querySelector(selector) {
        return this.querySelectorAll(selector)[0] || null;
    }
    querySelectorAll(selector) {
        const matches = child => selector.startsWith('.')
            ? child.className.split(' ').includes(selector.slice(1))
            : selector === 'input[type="checkbox"]' && child.type === 'checkbox';
        return this.children.flatMap(child => [
            ...(matches(child) ? [child] : []),
            ...(child.querySelectorAll?.(selector) || [])
        ]);
    }
}

function inventoryItem(state, productId, storeId = '100') {
    return {
        'bt.state': state,
        'bt.productId': productId,
        'bt.productName': `${state} product ${productId}`,
        'bt.storeId': storeId,
        'bt.quantity': 3,
        'bt.listingType': 'Allocation',
        'geo.location': { lat: state === 'VA' ? 37.5 : 35.8, lon: -78.6 },
        '@timestamp': '2026-09-17T12:00:00Z'
    };
}

function response(inventory) {
    return { ok: true, json: async () => inventory };
}

function deferred() {
    let resolve;
    const promise = new Promise(done => { resolve = done; });
    return { promise, resolve };
}

function application(fetch) {
    const elements = new Map();
    const getElement = id => {
        if (!elements.has(id)) elements.set(id, new Element());
        return elements.get(id);
    };
    getElement('error').hidden = true;
    getElement('product-dropdown').style.display = 'none';
    const map = { fitBounds() {}, setZoom() {}, getZoom: () => 7 };
    const context = vm.createContext({
        console: { log() {}, error() {}, warn() {} },
        URL,
        URLSearchParams,
        AbortController,
        setTimeout,
        clearTimeout,
        fetch,
        localStorage: { getItem: () => null, setItem() {} },
        document: {
            getElementById: getElement,
            createElement: tag => new Element(tag),
            querySelector: () => null,
            querySelectorAll: selector => selector === '.filter-buttons button'
                ? [getElement('select-products-button'), getElement('clear-products-button')]
                : [],
            addEventListener() {},
            body: new Element('body'),
            head: new Element('head')
        },
        window: { location: { search: '' }, matchMedia: () => ({ matches: false }) },
        google: { maps: {
            Marker: class {
                constructor(options) { Object.assign(this, options); }
                setMap(value) { this.map = value; }
                getPosition() { return this.position; }
                addListener() {}
            },
            LatLngBounds: class { extend() {} },
            event: { addListenerOnce() {} }
        } },
        testMap: map
    });
    vm.runInContext(script, context, { filename: 'index.html' });
    const run = source => vm.runInContext(source, context);
    run("regionInitialized = true; selectedRegion = 'VA'; map = testMap; infoWindow = { close() {} };");
    return { run, getElement, context };
}

test('changing region removes unavailable product selections and refreshes chips', async () => {
    const app = application(async url => response([
        inventoryItem(url.includes('-va.') ? 'VA' : 'NC', url.includes('-va.') ? 'va-only' : 'nc-only')
    ]));
    await app.run('loadInventory()');
    app.run("toggleProduct('va-only')");
    assert.equal(app.run('selectedProducts.size'), 1);
    app.getElement('region-select').value = 'NC';
    await app.run('filterByRegion()');
    assert.equal(app.run('selectedProducts.size'), 0);
    assert.equal(app.getElement('selected-products').children.length, 0);
    assert.equal(app.run("allInventory[0]['bt.state']"), 'NC');
    assert.equal(String(app.getElement('stores-count').textContent), '1');
    assert.doesNotThrow(() => app.run("toggleProduct('nc-only')"));
});

test('late inventory responses cannot replace the most recently selected region', async () => {
    const started = deferred();
    const older = deferred();
    const app = application(url => {
        if (url.includes('-va.')) {
            started.resolve();
            return older.promise;
        }
        return Promise.resolve(response([inventoryItem('NC', 'nc-only')]));
    });
    const firstLoad = app.run('loadInventory()');
    await started.promise;
    app.getElement('region-select').value = 'NC';
    await app.run('filterByRegion()');
    older.resolve(response([inventoryItem('VA', 'va-only')]));
    await firstLoad;
    assert.equal(app.run('selectedRegion'), 'NC');
    assert.equal(app.run("allInventory[0]['bt.state']"), 'NC');
    assert.equal(app.run("Object.hasOwn(allProducts, 'va-only')"), false);
    assert.equal(app.getElement('loading').style.display, 'none');
});

test('failed loads remove stale markers and a later successful load clears the error', async () => {
    let fail = false;
    const app = application(async () => {
        if (fail) throw new Error('Simulated unavailable inventory');
        return response([inventoryItem('VA', 'va-only')]);
    });
    await app.run('loadInventory()');
    app.run("toggleProduct('va-only')");
    assert.equal(app.getElement('selected-products').children.length, 1);
    const oldMarker = app.run('markers[0]');
    assert.ok(oldMarker);
    fail = true;
    await app.run('loadInventory()');
    assert.equal(app.getElement('error').hidden, false);
    assert.equal(app.run('markers.length'), 0);
    assert.equal(oldMarker.map, null);
    const inventoryControls = [
        'product-search', 'listing-select', 'select-products-button', 'clear-products-button'
    ];
    for (const id of inventoryControls) {
        assert.equal(app.getElement(id).disabled, true, `${id} cannot act on stale inventory`);
    }
    assert.equal(app.getElement('selected-products').hidden, true);
    fail = false;
    await app.run('loadInventory()');
    assert.equal(app.getElement('error').hidden, true);
    assert.equal(app.getElement('loading').style.display, 'none');
    assert.equal(app.run('markers.length'), 1);
    for (const id of inventoryControls) {
        assert.equal(app.getElement(id).disabled, false, `${id} is usable after recovery`);
    }
    assert.equal(app.getElement('selected-products').hidden, false);
    assert.equal(app.getElement('selected-products').children.length, 1);
});

test('empty filtered results retain inventory freshness without displaying Invalid Date', () => {
    const app = application(async () => response([]));
    app.context.fixture = [inventoryItem('VA', 'va-only')];
    app.run('allInventory = fixture; updateStats(allInventory)');
    const freshness = String(app.getElement('last-updated').textContent);
    app.run('updateStats([])');
    assert.equal(String(app.getElement('total-items').textContent), '0');
    assert.equal(String(app.getElement('last-updated').textContent), freshness);
    assert.doesNotMatch(freshness, /Invalid Date/);
    app.run('allInventory = []; updateStats([])');
    assert.doesNotMatch(String(app.getElement('last-updated').textContent), /Invalid Date/);
});

test('stores with identical IDs in different states count separately', () => {
    const app = application(async () => response([]));
    app.context.fixture = [
        inventoryItem('VA', 'va-only', '100'),
        inventoryItem('NC', 'nc-only', '100'),
        inventoryItem('VA', 'va-other', '100')
    ];
    app.run('allInventory = fixture; updateStats(allInventory)');
    assert.equal(String(app.getElement('stores-count').textContent), '2');
});

test('store popups render scraped inventory fields as text, not HTML', () => {
    const app = application(async () => response([]));
    let rendered;
    app.context.capture = content => { rendered = content; };
    const payload = '<img src=x onerror="alert(1)">';
    app.context.store = {
        storeId: '<script>alert(1)</script>',
        state: 'NC',
        county: '<b>Wake</b>',
        items: [
            { ...inventoryItem('NC', payload), 'bt.productName': payload, 'bt.storeurl': 'javascript:alert(1)' },
            { ...inventoryItem('NC', 'safe'), 'bt.storeurl': 'https://wakeabc.com/search-our-inventory/' }
        ]
    };
    app.run('infoWindow = { setContent: capture, open() {} }; showInfoWindow({}, store)');

    assert.equal(typeof rendered, 'object', 'popup content is a DOM node, not an HTML string');
    const nodes = [];
    const walk = node => { nodes.push(node); node.children.forEach(walk); };
    walk(rendered);
    assert.ok(nodes.every(node => node.innerHTML === ''), 'no popup node is populated with innerHTML');
    const texts = nodes.map(node => node.textContent);
    assert.ok(texts.includes('Store #<script>alert(1)</script>'));
    assert.ok(texts.includes('<b>Wake</b> County, NC'));
    assert.ok(texts.includes(payload));
    const links = nodes.filter(node => node.tagName === 'A');
    assert.equal(links.length, 1, 'one store page link; scraped store URLs are never linked');
    assert.equal(links[0].href, 'store.html?state=NC&id=100');
    assert.equal(app.run(`storePageUrl({ 'bt.state': 'NC', 'bt.storeId': '1 Main St & "x"#<y>' })`),
        'store.html?state=NC&id=1+Main+St+%26+%22x%22%23%3Cy%3E', 'store IDs are URL-encoded');
    assert.equal(app.run(`storePageUrl({ 'bt.state': 'XX', 'bt.storeId': '1' })`), null);
    assert.equal(app.run(`storePageUrl({ 'bt.state': 'VA', 'bt.storeId': '' })`), null);
});

test('store popups show valid prices and skip bad ones', () => {
    const app = application(async () => response([]));
    let rendered;
    app.context.capture = content => { rendered = content; };
    app.context.store = {
        storeId: '32',
        state: 'VA',
        items: [
            { ...inventoryItem('VA', 'a'), 'bt.price': 82.99 },
            { ...inventoryItem('VA', 'b'), 'bt.price': '<b>9</b>' },
            { ...inventoryItem('VA', 'c'), 'bt.price': -5 },
            { ...inventoryItem('VA', 'd'), 'bt.price': 1e12 },
            inventoryItem('VA', 'e')
        ]
    };
    app.run('infoWindow = { setContent: capture, open() {} }; showInfoWindow({}, store)');
    const texts = [];
    const walk = node => { texts.push(node.textContent); node.children.forEach(walk); };
    walk(rendered);
    assert.equal(texts.filter(text => text === 'Price:').length, 1, 'only the valid price is shown');
    assert.ok(texts.includes('$82.99'));
});

test('VA details come from products.json when it loads, NC items are untouched', async () => {
    const products = [
        { code: '000001', name: 'A', price: 84.99, rare: true, size: '750ml', category: 'AMERICAN WHISKEY' },
        { code: '000002', name: 'B', price: 1e12, rare: false },
        { code: 'bad', price: 1 },
        null
    ];
    const app = application(async url => {
        if (url === 'products.json') return response(products);
        return response(url.includes('-va.')
            ? [{ ...inventoryItem('VA', '000001'), 'bt.price': 82.99 },
               { ...inventoryItem('VA', '000002'), 'bt.price': 49.99, 'bt.rare': true },
               inventoryItem('VA', '000003')]
            : [{ ...inventoryItem('NC', '000001'), 'bt.state': 'NC' }]);
    });
    app.run("selectedRegion = 'all'");
    await app.run('loadInventory()');
    const item = (state, id) => app.run(`allInventory.find(i => i['bt.state'] === '${state}' && i['bt.productId'] === '${id}')`);
    const a = item('VA', '000001');
    assert.equal(a['bt.price'], 84.99, 'current price replaces the pulled one');
    assert.equal(a['bt.rare'], true);
    assert.equal(a['bt.size'], '750ml');
    const b = item('VA', '000002');
    assert.equal(b['bt.price'], 49.99, 'implausible catalog price keeps the pulled one');
    assert.equal(b['bt.rare'], false, 'unmarked in products.json');
    assert.equal(item('VA', '000003')['bt.rare'], undefined, 'codes not in products.json are unchanged');
    assert.equal(item('NC', '000001')['bt.rare'], undefined, 'NC items never use the VA catalog');
});

test('a missing or malformed products.json falls back to inventory details', async () => {
    for (const products of [() => { throw new Error('offline'); }, () => ({ ok: false }), () => response({ code: '000001' })]) {
        const app = application(async url => url === 'products.json'
            ? products()
            : response([{ ...inventoryItem('VA', '000001'), 'bt.price': 82.99, 'bt.rare': true }]));
        await app.run('loadInventory()');
        assert.equal(app.getElement('error').hidden, true, 'no error shown');
        assert.equal(app.run("allInventory[0]['bt.price']"), 82.99);
        assert.equal(app.run("allInventory[0]['bt.rare']"), true);
    }
});

test('store popups show a rare tag and the bottle size as text', () => {
    const app = application(async () => response([]));
    let rendered;
    app.context.capture = content => { rendered = content; };
    app.context.store = {
        storeId: '32', state: 'VA',
        items: [
            { ...inventoryItem('VA', 'a'), 'bt.rare': true, 'bt.size': '<i>750ml</i>' },
            { ...inventoryItem('VA', 'b'), 'bt.rare': 'yes' }
        ]
    };
    app.run('infoWindow = { setContent: capture, open() {} }; showInfoWindow({}, store)');
    const texts = [];
    const walk = node => { texts.push(node.textContent); node.children.forEach(walk); };
    walk(rendered);
    assert.equal(texts.filter(text => text === 'Rare').length, 1, 'only a literal true marks a bottle rare');
    assert.ok(texts.includes('<i>750ml</i>'), 'size is rendered as text');
});

test('product IDs that name Object.prototype members do not pollute prototypes', async () => {
    const app = application(async () => response([
        inventoryItem('VA', '__proto__'),
        inventoryItem('VA', 'constructor'),
        inventoryItem('VA', 'toString'),
        inventoryItem('VA', 'normal')
    ]));
    await app.run('loadInventory()');
    assert.equal(app.run('({}).count'), undefined, 'Object.prototype gained a count property');
    assert.equal(app.run('({}).quantity'), undefined, 'Object.prototype gained a quantity property');
    assert.equal(app.run('typeof ({}).toString'), 'function');
    assert.equal(app.run('JSON.stringify(Object.keys(allProducts).sort())'), '["__proto__","constructor","normal","toString"]');
    assert.equal(app.run("allProducts['__proto__'].count"), 1);
});

test('index.html has no inline scripts or event handler attributes', () => {
    assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)[^>]*>/i, 'inline <script> without src');
    assert.doesNotMatch(html, /\son[a-z]+\s*=/i, 'inline on* event handler attribute');
    assert.match(html, /<script src="app.js"><\/script>/);
});

test('inventory files are revalidated instead of read from the browser cache', async () => {
    const calls = [];
    const app = application(async (url, options) => {
        calls.push({ url, cache: options && options.cache });
        return response([inventoryItem('VA', 'p')]);
    });
    for (const region of ['VA', 'NC', 'all']) {
        app.run(`selectedRegion = '${region}'`);
        await app.run('loadInventory()');
    }
    assert.ok(calls.length >= 4, `expected inventory requests, got ${calls.length}`);
    for (const call of calls) {
        assert.equal(call.cache, 'no-cache', `${call.url} may be served from the cache`);
    }
});

test('rare, category and price filters narrow VA markers and the product list', async () => {
    const item = (id, price, category, rare) => ({
        ...inventoryItem('VA', id, id), 'bt.price': price, 'bt.category': category, 'bt.rare': rare,
        'geo.location': { lat: 37 + Number(id[0]) / 10, lon: -78.6 }
    });
    const app = application(async url => url.includes('products.json')
        ? { ok: false }
        : response([
            item('111111', 82.99, 'AMERICAN WHISKEY', true),
            item('222222', 149.99, 'SCOTCH WHISKY', false),
            item('333333', 249.99, 'AMERICAN WHISKEY', true),
            { ...inventoryItem('VA', '444444', '444444'), 'bt.category': 'AMERICAN WHISKEY', 'geo.location': { lat: 37.4, lon: -78.6 } } // no price
        ]));
    await app.run('loadInventory()');
    const shown = () => app.run("markers.length");
    const products = () => app.run('Object.keys(window.filteredProducts).sort().join()');
    const select = app.getElement('category-select');
    assert.deepEqual(select.children.map(o => [o.value, o.textContent]),
        [['all', 'All Categories'], ['AMERICAN WHISKEY', 'American Whiskey'], ['SCOTCH WHISKY', 'Scotch Whisky']]);
    assert.equal(shown(), 4);

    app.getElement('rare-only').checked = true;
    app.run('filterByDetails()');
    assert.equal(shown(), 2);
    assert.equal(products(), '111111,333333');

    app.getElement('price-min').value = '99.99';
    app.run('filterByDetails()');
    assert.equal(products(), '333333');

    app.getElement('rare-only').checked = false;
    select.value = 'SCOTCH WHISKY';
    app.getElement('price-max').value = '200';
    app.run('filterByDetails()');
    assert.equal(products(), '222222');

    // Garbage in a price box is ignored (and marked invalid), not treated as 0.
    select.value = 'all';
    app.getElement('price-min').value = '1e9';
    app.getElement('price-max').value = '';
    app.run('filterByDetails()');
    assert.equal(app.getElement('price-min').getAttribute('aria-invalid'), 'true');
    assert.equal(shown(), 4);

    app.getElement('price-min').value = '10';
    app.run('filterByDetails()');
    assert.equal(shown(), 3, 'items without a price are hidden while a price limit is set');

    app.run('resetFilters()');
    assert.equal(app.run('detailFiltersActive()'), false);
    assert.equal(app.getElement('price-min').value, '');
    assert.equal(shown(), 4);
});

test('detail filters do not hide NC inventory, which has no price or category', async () => {
    const app = application(async () => response([inventoryItem('NC', 'nc-only')]));
    app.run("selectedRegion = 'NC'; rareOnly = true; priceMin = 100");
    await app.run('loadInventory()');
    assert.equal(app.run('markers.length'), 1);
    app.run("updateListingVisibility('NC')");
    assert.equal(app.getElement('detail-filters').hidden, true);
});

test('category names from inventory are set as text, never parsed as HTML', async () => {
    const app = application(async url => url.includes('products.json')
        ? { ok: false }
        : response([{ ...inventoryItem('VA', '111111'), 'bt.category': '<img src=x onerror=alert(1)>' }]));
    await app.run('loadInventory()');
    const option = app.getElement('category-select').children[1];
    assert.equal(option.value, '<img src=x onerror=alert(1)>');
    assert.equal(option.innerHTML, '');
});

test('list view shows the filtered rows, sorts them, and sets every value as text', async () => {
    const item = (id, name, price, quantity, extra = {}) => ({
        ...inventoryItem('VA', id, id), 'bt.productName': name, 'bt.price': price, 'bt.quantity': quantity,
        'bt.storeurl': `https://www.abc.virginia.gov/stores/${id}`, ...extra
    });
    const app = application(async url => url.includes('products.json')
        ? { ok: false }
        : response([
            item('300', 'Weller 12', 49.99, 2, { 'bt.rare': true }),
            item('20', '<b>Blanton</b>', 82.99, 7),
            item('1000', 'Aberlour 12', undefined, 4)
        ]));
    await app.run('loadInventory()');
    assert.equal(app.getElement('list-body').children.length, 0, 'the list is not drawn while the map is shown');
    app.run("setView('list')");
    assert.equal(app.getElement('map').hidden, true);
    assert.equal(app.getElement('list-view').hidden, false);
    assert.equal(app.getElement('view-list-button').getAttribute('aria-pressed'), 'true');
    const column = n => app.getElement('list-body').children.map(row => String(row.children[n].textContent));
    assert.deepEqual(column(0), ['<b>Blanton</b>', 'Aberlour 12', 'Weller 12'].sort((a, b) => a.localeCompare(b)));
    assert.equal(app.getElement('list-body').children[0].children[0].innerHTML, '', 'names are text, not HTML');
    assert.equal(String(app.getElement('list-note').textContent), '3 rows');

    for (const [sort, expected] of [
        ['price-desc', ['$82.99', '$49.99', '']],
        ['price-asc', ['$49.99', '$82.99', '']],
        ['quantity', ['7', '4', '2']]
    ]) {
        app.getElement('list-sort').value = sort;
        app.run('sortList()');
        assert.deepEqual(column(sort === 'quantity' ? 3 : 2), expected, sort);
    }
    app.getElement('list-sort').value = 'store';
    app.run('sortList()');
    const stores = app.getElement('list-body').children.map(row => String(row.children[4].children[0].textContent));
    assert.deepEqual(stores, ['#20', '#300', '#1000'], 'store numbers sort numerically');
    const link = app.getElement('list-body').children[0].children[4].children[0];
    assert.equal(link.href, 'store.html?state=VA&id=20');
    assert.equal(link.target, '_blank');

    app.getElement('list-sort').value = '__proto__';
    app.run('sortList()');
    assert.equal(app.run('listSort'), 'product', 'unknown sort values fall back');

    app.getElement('rare-only').checked = true;
    app.run('filterByDetails()');
    assert.deepEqual(column(0), ['Weller 12'], 'the list follows the filters');
    const rareTag = app.getElement('list-body').children[0].children[0].children[0];
    assert.equal(String(rareTag.textContent), 'Rare');
});

test('zip code search filters by distance, sorts the list by it, and validates the lookup file', async () => {
    const at = (id, lat, lon) => ({ ...inventoryItem('VA', id, id), 'geo.location': { lat, lon } });
    let zipFetches = 0;
    const app = application(async url => {
        if (url.includes('products.json')) return { ok: false };
        if (url.includes('zip-centroids.json')) {
            zipFetches++;
            return response({
                '23219': [37.541, -77.435],              // Richmond
                '__proto__': [0, 0], '2222': [1, 1],      // bad keys
                '99999': ['37', -77], '88888': [1e9, 0]   // bad points
            });
        }
        return response([
            at('1', 37.55, -77.45),   // Richmond, ~1 mi
            at('2', 37.27, -79.94),   // Roanoke, ~140 mi
            at('3', 38.03, -78.48)    // Charlottesville, ~65 mi
        ]);
    });
    await app.run('loadInventory()');
    app.run("setView('list')");
    const zip = app.getElement('zip-input');
    const radius = app.getElement('radius-select');
    const stores = () => app.getElement('list-body').children.map(row => String(row.children[4].textContent || row.children[4].children[0]?.textContent));

    zip.value = '23219';
    radius.value = '100';
    await app.run('filterByLocation()');
    assert.deepEqual(stores(), ['#1', '#3'], 'sorted nearest first, Roanoke is out of range');
    assert.equal(app.run('listSort'), 'distance');
    assert.equal(app.getElement('list-distance-header').hidden, false);
    assert.match(String(app.getElement('list-body').children[0].children[5].textContent), /^\d+\.\d mi$/);

    radius.value = 'any';
    await app.run('filterByLocation()');
    assert.deepEqual(stores(), ['#1', '#3', '#2']);

    for (const bad of ['99999', '88888']) {
        zip.value = bad;
        await app.run('filterByLocation()');
        assert.equal(app.run('searchOrigin'), null, `${bad} must not be accepted`);
        assert.equal(zip.getAttribute('aria-invalid'), 'true');
    }
    assert.equal(await app.run("loadZipCentroids().then(t => t.size)"), 1);
    assert.equal(zipFetches, 1, 'the lookup file is fetched once');
    assert.equal(app.run('listSort'), 'product', 'distance sort is dropped without a zip');

    zip.value = '2321';
    await app.run('filterByLocation()');
    assert.equal(zip.getAttribute('aria-invalid'), 'false', 'a partly typed zip is not an error');

    zip.value = '23219';
    radius.value = '5';
    await app.run('filterByLocation()');
    assert.deepEqual(stores(), ['#1']);
    app.run('resetFilters()');
    assert.equal(app.run('searchOrigin'), null);
    assert.equal(zip.value, '');
    assert.equal(app.run('markers.length'), 3);
});

test('without a Maps API key the inventory still loads in the list view', async () => {
    const app = application(async url => url.includes('products.json') ? { ok: false } : response([inventoryItem('VA', 'va-only')]));
    app.run('map = undefined');
    app.run('loadGoogleMaps()');
    await new Promise(resolve => setTimeout(resolve, 0));
    await app.run('loadInventory()');
    assert.equal(app.run('currentView'), 'list');
    assert.equal(app.getElement('view-map-button').disabled, true);
    assert.equal(app.getElement('error').hidden, true);
    assert.equal(app.getElement('list-body').children.length, 1);
    app.run("setView('map')");
    assert.equal(app.run('currentView'), 'list', 'the map cannot be chosen without a key');
});

test('list sorting is reused until the rows or the sort change', async () => {
    const app = application(async url => url.includes('products.json') ? { ok: false } : response([
        { ...inventoryItem('VA', 'b', '2'), 'bt.productName': 'B', 'bt.price': 10 },
        { ...inventoryItem('VA', 'a', '1'), 'bt.productName': 'A', 'bt.price': 20 }
    ]));
    await app.run('loadInventory()');
    const first = app.run("listSort = 'product'; sortedForList(lastFiltered)");
    assert.equal(app.run('sortedForList(lastFiltered)'), first, 'same rows and sort reuse the result');
    assert.deepEqual([...app.run("listSort = 'price-desc'; sortedForList(lastFiltered)")].map(i => i['bt.productName']), ['A', 'B']);
    assert.deepEqual([...app.run("listSort = 'price-asc'; sortedForList(lastFiltered)")].map(i => i['bt.productName']), ['B', 'A']);
    app.run('applyFilters()');
    assert.notEqual(app.run('sortedForList(lastFiltered)'), first, 'new filter results are sorted again');
});

test('size filter lists sizes smallest first and filters by exact size', async () => {
    const item = (id, size) => ({ ...inventoryItem('VA', id, id), 'bt.size': size, 'geo.location': { lat: 37 + Number(id) / 10, lon: -78.6 } });
    const app = application(async url => url.includes('products.json') ? { ok: false } : response([
        item('1', '1.75L'), item('2', '750ml'), item('3', '375ml'), item('4', '1L'), item('5', '750ml'),
        item('6', '<b>odd</b>'), { ...inventoryItem('VA', '7', '7'), 'geo.location': { lat: 37.7, lon: -78.6 } } // no size
    ]));
    await app.run('loadInventory()');
    const select = app.getElement('size-select');
    assert.deepEqual(select.children.map(o => o.value), ['all', '375ml', '750ml', '1L', '1.75L', '<b>odd</b>']);
    assert.equal(select.children[5].innerHTML, '', 'sizes are text, not HTML');
    select.value = '750ml';
    app.run('filterByDetails()');
    assert.equal(app.run('markers.length'), 2);
    assert.equal(app.run('Object.keys(window.filteredProducts).sort().join()'), '2,5');
    app.run('resetFilters()');
    assert.equal(app.run('selectedSize'), 'all');
    assert.equal(select.value, 'all');
    assert.equal(app.run('markers.length'), 7);
});

test('the product search matches VA product codes and shows them', async () => {
    const app = application(async url => response(url.includes('-va.')
        ? [inventoryItem('VA', '016850'), inventoryItem('VA', '018006', '101')]
        : []));
    await app.run('loadInventory()');
    const search = app.getElement('product-search');
    assert.match(search.placeholder, /by name or code/);
    search.value = '016850';
    app.run("handleProductSearch({ target: document.getElementById('product-search') })");
    const labels = app.getElement('product-dropdown').children
        .filter(child => child.className === 'product-option')
        .map(option => option.children[1].textContent);
    assert.deepEqual(labels, ['VA product 016850 · 016850 (3 bottles at 1 location)']);
});

test('?view= links pick the map or list, and the header marks the current view', () => {
    const app = application(async () => response([]));
    assert.equal(app.run("viewFromQuery('?view=list')"), 'list');
    assert.equal(app.run("viewFromQuery('?view=map')"), 'map');
    for (const bad of ['', '?view=LIST', '?view=<b>', '?other=list', '?view=list&view=map']) {
        const expected = bad === '?view=list&view=map' ? 'list' : null;
        assert.equal(app.run(`viewFromQuery(${JSON.stringify(bad)})`), expected, bad);
    }
    app.run("setView('list', false)");
    assert.equal(app.getElement('nav-list').getAttribute('aria-current'), 'page');
    assert.equal(app.getElement('nav-map').getAttribute('aria-current'), null);
    app.run("setView('map', false)");
    assert.equal(app.getElement('nav-map').getAttribute('aria-current'), 'page');
    assert.equal(app.getElement('nav-list').getAttribute('aria-current'), null);
});
