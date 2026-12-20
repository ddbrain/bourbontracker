// Store page: everything one store has in stock, from the saved inventory,
// and (VA, when served by `go run ./cmd/server`) a live refresh of just this
// store from VA ABC. Uses helpers from common.js.

const STORE_ID_LIMIT = 120;
let storeState = 'VA';
let storeId = '';
let storeItems = [];
let productCatalog = new Map();
let liveRefresh = false;
let serverStatus = null;
let storeSort = 'product';
let storeSearch = '';
let storeRareOnly = false;

const STORE_SORTS = {
    product: null,
    'price-desc': item => -(storePrice(item) ?? -1),
    'price-asc': item => storePrice(item) ?? Infinity,
    quantity: item => -(Number(item['bt.quantity']) || 0)
};
const STORE_COLLATOR = new Intl.Collator();

function storePrice(item) {
    return formatPrice(item['bt.price']) ? item['bt.price'] : null;
}

// Reads ?state=VA&id=32. Returns false when the link is malformed.
function readStoreParams(search) {
    const params = new URLSearchParams(search);
    const state = params.get('state') || 'VA';
    const id = (params.get('id') || '').trim();
    if ((state !== 'VA' && state !== 'NC') || !id || id.length > STORE_ID_LIMIT) return false;
    if (state === 'VA' && !/^[0-9]{1,4}$/.test(id)) return false;
    storeState = state;
    storeId = id;
    return true;
}

// Keeps only well-formed items for this store; inventory files and API
// responses are treated as untrusted.
function itemsForStore(inventory) {
    if (!Array.isArray(inventory)) return [];
    return inventory.filter(item => item && typeof item === 'object' &&
        item['bt.state'] === storeState && String(item['bt.storeId']) === storeId &&
        Number(item['bt.quantity']) > 0);
}

async function fetchJSON(url, options) {
    const response = await fetch(url, { cache: 'no-cache', ...options });
    let body = null;
    try {
        body = await response.json();
    } catch (error) {
        body = null;
    }
    if (!response.ok) {
        const message = body && typeof body.error === 'string' ? body.error : `HTTP ${response.status}`;
        throw new Error(message.slice(0, 300));
    }
    return body;
}

// The local server answers /api/status; python's http.server returns 404.
async function loadServerStatus() {
    try {
        const status = await fetchJSON('/api/status');
        return status && status.refresh === true ? status : null;
    } catch (error) {
        return null;
    }
}

async function loadStore() {
    setStatus('Loading inventory…');
    try {
        serverStatus = await loadServerStatus();
        liveRefresh = storeState === 'VA' && serverStatus !== null;
        let items;
        if (liveRefresh) {
            // Just this store's items, instead of downloading the whole file.
            const body = await fetchJSON(`/api/va/stores/${encodeURIComponent(storeId)}`);
            items = body ? body.items : [];
        } else {
            items = await fetchJSON(storeState === 'VA' ? 'inventory-va.json' : 'inventory-nc.json');
        }
        if (storeState === 'VA') productCatalog = await loadProductCatalog();
        storeItems = applyProductCatalog(itemsForStore(items), productCatalog);
        setStatus('');
    } catch (error) {
        console.error('Store inventory not loaded:', error);
        storeItems = [];
        setStatus('The inventory could not be loaded. Is the server running?', true);
    }
    renderStore();
}

async function refreshStore() {
    const button = document.getElementById('refresh-button');
    button.disabled = true;
    const requests = Number(serverStatus?.requestsPerStore) || 0;
    setStatus(requests > 0
        ? `Asking VA ABC for this store's inventory (${requests} request${requests === 1 ? '' : 's'}, ${serverStatus.delay} apart)…`
        : 'Asking VA ABC for this store\'s inventory…');
    document.getElementById('store-page').setAttribute('aria-busy', 'true');
    try {
        const body = await fetchJSON(`/api/va/stores/${encodeURIComponent(storeId)}/refresh`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: '{}'
        });
        storeItems = applyProductCatalog(itemsForStore(body?.items), productCatalog);
        const when = new Date(body?.refreshedAt);
        setStatus(`Updated from VA ABC${Number.isFinite(when.getTime()) ? ` at ${when.toLocaleTimeString()}` : ''}: ${storeItems.length} product${storeItems.length === 1 ? '' : 's'} in stock.`);
    } catch (error) {
        setStatus(`Refresh failed: ${error.message}`, true);
    } finally {
        document.getElementById('store-page').removeAttribute('aria-busy');
        button.disabled = false;
        renderStore();
    }
}

function setStatus(message, isError = false) {
    const status = document.getElementById('store-status');
    status.textContent = message;
    status.className = isError ? 'status-error' : '';
}

function sortedStoreItems() {
    const keyOf = STORE_SORTS[storeSort] || null;
    const search = storeSearch.toLowerCase();
    return storeItems
        .filter(item => !storeRareOnly || item['bt.rare'] === true)
        .filter(item => !search || `${item['bt.productName']} ${item['bt.productId']}`.toLowerCase().includes(search))
        .map(item => ({ item, key: keyOf ? keyOf(item) : 0, name: String(item['bt.productName']) }))
        .sort((a, b) => (a.key - b.key) || STORE_COLLATOR.compare(a.name, b.name))
        .map(row => row.item);
}

function renderStore() {
    const first = storeItems[0];
    const title = storeState === 'NC' ? storeId : `Store #${storeId}`;
    document.getElementById('store-title').textContent = title;
    document.title = `${title} - Cask Watch`;
    const county = first && typeof first['bt.county'] === 'string' && first['bt.county'];
    document.getElementById('store-subtitle').textContent = storeState === 'NC'
        ? `${county ? `${county} County, ` : ''}North Carolina (Wake ABC)`
        : 'Virginia ABC';

    renderLinks(first);
    renderSummary();
    document.getElementById('refresh-button').hidden = !liveRefresh;
    document.getElementById('refresh-help').hidden = liveRefresh || storeState !== 'VA';

    const rows = sortedStoreItems();
    const body = document.getElementById('store-body');
    body.replaceChildren(...rows.map(item => {
        const row = document.createElement('tr');
        const product = createTextElement('td', item['bt.productName'], 'list-product');
        if (item['bt.rare'] === true) product.appendChild(createTextElement('span', 'Rare', 'rare-tag'));
        product.appendChild(createTextElement('div', item['bt.productId'], 'product-code'));
        row.append(
            product,
            createTextElement('td', typeof item['bt.category'] === 'string' ? categoryLabel(item['bt.category'].slice(0, 60)) : ''),
            createTextElement('td', typeof item['bt.size'] === 'string' ? item['bt.size'].slice(0, 20) : ''),
            createTextElement('td', formatPrice(item['bt.price']) || '', 'list-number'),
            createTextElement('td', String(Number(item['bt.quantity']) || 0), 'list-number')
        );
        return row;
    }));
    const empty = document.getElementById('store-empty');
    empty.hidden = rows.length > 0;
    empty.textContent = storeItems.length === 0
        ? 'Nothing from the product list is in stock here in the saved inventory.'
        : 'No products match the search.';
}

function renderSummary() {
    const bottles = storeItems.reduce((sum, item) => sum + (Number(item['bt.quantity']) || 0), 0);
    const rare = storeItems.filter(item => item['bt.rare'] === true).length;
    const latest = storeItems.reduce((max, item) => {
        const time = new Date(item['@timestamp']).getTime();
        return Number.isFinite(time) ? Math.max(max, time) : max;
    }, -Infinity);
    document.getElementById('summary-products').textContent = storeItems.length.toLocaleString();
    document.getElementById('summary-bottles').textContent = bottles.toLocaleString();
    document.getElementById('summary-rare').textContent = rare.toLocaleString();
    document.getElementById('summary-updated').textContent = Number.isFinite(latest)
        ? new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' }).format(latest)
        : 'Not available';
}

function renderLinks(first) {
    const links = document.getElementById('store-links');
    const anchors = [];
    const official = storeState === 'VA'
        ? `https://www.abc.virginia.gov/stores/${encodeURIComponent(storeId)}`
        : safeExternalUrl(first?.['bt.storeurl']);
    if (official) anchors.push([storeState === 'VA' ? 'VA ABC store page' : 'Wake ABC website', official]);
    const location = first?.['geo.location'];
    if (location && Number.isFinite(location.lat) && Number.isFinite(location.lon)) {
        anchors.push(['Directions', `https://www.google.com/maps/dir/?api=1&destination=${location.lat},${location.lon}`]);
    }
    links.replaceChildren(...anchors.map(([text, href]) => {
        const link = createTextElement('a', text, 'store-action');
        link.href = href;
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        return link;
    }));
}

function startStorePage() {
    if (!readStoreParams(window.location.search)) {
        document.getElementById('store-title').textContent = 'Store not found';
        setStatus('This store link is not valid. Go back to the map and choose a store.', true);
        document.getElementById('store-tools').hidden = true;
        return;
    }
    document.getElementById('refresh-button').addEventListener('click', refreshStore);
    document.getElementById('store-search').addEventListener('input', event => {
        storeSearch = String(event.target.value || '');
        renderStore();
    });
    document.getElementById('store-rare').addEventListener('change', event => {
        storeRareOnly = event.target.checked === true;
        renderStore();
    });
    document.getElementById('store-sort').addEventListener('change', event => {
        storeSort = Object.hasOwn(STORE_SORTS, event.target.value) ? event.target.value : 'product';
        renderStore();
    });
    loadStore();
}

document.addEventListener('DOMContentLoaded', startStorePage);
