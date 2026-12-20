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

const PROGRESS_POLL_MS = 400;
let overlayTimers = [];
let overlayStarted = 0;

async function refreshStore() {
    const button = document.getElementById('refresh-button');
    button.disabled = true;
    setStatus('');
    showOverlay();
    document.getElementById('store-page').setAttribute('aria-busy', 'true');
    try {
        const body = await fetchJSON(`/api/va/stores/${encodeURIComponent(storeId)}/refresh`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: '{}'
        });
        storeItems = applyProductCatalog(itemsForStore(body?.items), productCatalog);
        const when = new Date(body?.refreshedAt);
        const summary = `${storeItems.length} product${storeItems.length === 1 ? '' : 's'} in stock`;
        setStatus(`Updated from VA ABC${Number.isFinite(when.getTime()) ? ` at ${when.toLocaleTimeString()}` : ''}: ${summary}.`);
        finishOverlay(true, `${summary[0].toUpperCase()}${summary.slice(1)}`);
    } catch (error) {
        setStatus(`Refresh failed: ${error.message}`, true);
        finishOverlay(false, error.message);
    } finally {
        document.getElementById('store-page').removeAttribute('aria-busy');
        button.disabled = false;
        renderStore();
    }
}

// Shows the refresh overlay and starts asking the server how far it has got.
function showOverlay() {
    clearOverlayTimers();
    const started = Date.now();
    overlayStarted = started;
    const total = Number(serverStatus?.requestsPerStore) || 0;
    document.getElementById('overlay-title').textContent = storeState === 'NC' ? `Refreshing ${storeId}` : `Refreshing Store #${storeId}`;
    document.getElementById('overlay-spinner').hidden = false;
    document.getElementById('overlay-icon').hidden = true;
    document.getElementById('overlay-close').hidden = true;
    document.getElementById('overlay-note').textContent = '';
    document.getElementById('refresh-overlay').className = '';
    renderProgress({ active: true, phase: 'requesting', requests: 0, total, retries: 0 }, started);
    document.getElementById('refresh-overlay').hidden = false;
    let latest = null;
    overlayTimers.push(setInterval(async () => {
        latest = await pollRefreshProgress() || latest;
    }, PROGRESS_POLL_MS));
    overlayTimers.push(setInterval(() => {
        if (latest) renderProgress(latest, started);
        else renderElapsed(started, null);
    }, 250));
}

// Fetches the server's progress for this store's refresh, or null.
async function pollRefreshProgress() {
    try {
        const progress = await fetchJSON('/api/refresh/progress');
        if (!progress || progress.active !== true || progress.store !== storeId) return null;
        renderProgress(progress, null);
        return progress;
    } catch (error) {
        return null;
    }
}

// Draws "request X of Y", the progress bar, and the time estimate.
function renderProgress(progress, started) {
    const total = Math.max(0, Math.min(1000, Number(progress.total) || 0));
    const requests = Math.max(0, Math.min(total || 1000, Number(progress.requests) || 0));
    const retries = Math.max(0, Number(progress.retries) || 0);
    let step;
    let percent;
    if (progress.phase === 'saving') {
        step = 'Saving to inventory-va.json…';
        percent = 100;
    } else if (requests === 0) {
        step = 'Connecting to VA ABC…';
        percent = 0;
    } else {
        step = total > 0 ? `Sending request ${requests} of ${total} to VA ABC` : `Sending request ${requests} to VA ABC`;
        // A request is half done while it is in flight.
        percent = total > 0 ? Math.round(((requests - 0.5) / total) * 95) : 0;
    }
    document.getElementById('overlay-step').textContent = step;
    const bar = document.getElementById('overlay-bar');
    bar.setAttribute('aria-valuenow', String(percent));
    document.getElementById('overlay-fill').style.width = `${percent}%`;
    document.getElementById('overlay-note').textContent = retries > 0
        ? `VA ABC returned an error; retrying with a longer wait (${retries} ${retries === 1 ? 'retry' : 'retries'} so far).`
        : '';
    const average = Number(serverStatus?.delayAverageMs) || 1000;
    const left = progress.phase === 'saving' || total === 0 ? null : Math.max(1, Math.round(((total - requests) * average + 1000) / 1000));
    const startedAt = started ?? (Date.parse(progress.started) || null);
    if (startedAt) renderElapsed(startedAt, left);
}

function renderElapsed(started, secondsLeft) {
    const elapsed = Math.max(0, Math.round((Date.now() - started) / 1000));
    document.getElementById('overlay-time').textContent = secondsLeft === null
        ? `${elapsed} s elapsed`
        : `${elapsed} s elapsed · about ${secondsLeft} s left`;
}

// Shows the result. Success closes by itself; an error waits for Close.
function finishOverlay(ok, message) {
    clearOverlayTimers();
    document.getElementById('overlay-spinner').hidden = true;
    const icon = document.getElementById('overlay-icon');
    icon.hidden = false;
    icon.textContent = ok ? '✓' : '✕';
    document.getElementById('refresh-overlay').className = ok ? 'overlay-done' : 'overlay-failed';
    const name = storeState === 'NC' ? storeId : `Store #${storeId}`;
    document.getElementById('overlay-title').textContent = ok ? `${name} updated` : 'Refresh failed';
    document.getElementById('overlay-step').textContent = message;
    const seconds = Math.max(0, Math.round((Date.now() - overlayStarted) / 1000));
    document.getElementById('overlay-time').textContent = ok ? `Finished in ${seconds} s` : `Stopped after ${seconds} s`;
    document.getElementById('overlay-note').textContent = ok ? '' : 'The saved inventory was not changed.';
    if (ok) {
        document.getElementById('overlay-fill').style.width = '100%';
        document.getElementById('overlay-bar').setAttribute('aria-valuenow', '100');
        overlayTimers.push(setTimeout(hideOverlay, 1500));
    } else {
        const close = document.getElementById('overlay-close');
        close.hidden = false;
        close.focus();
    }
}

function hideOverlay() {
    clearOverlayTimers();
    document.getElementById('refresh-overlay').hidden = true;
    document.getElementById('refresh-button').focus();
}

function clearOverlayTimers() {
    overlayTimers.forEach(timer => { clearInterval(timer); clearTimeout(timer); });
    overlayTimers = [];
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
    setupSiteNav();
    if (!readStoreParams(window.location.search)) {
        document.getElementById('store-title').textContent = 'Store not found';
        setStatus('This store link is not valid. Go back to the map and choose a store.', true);
        document.getElementById('store-tools').hidden = true;
        return;
    }
    document.getElementById('refresh-button').addEventListener('click', refreshStore);
    document.getElementById('overlay-close').addEventListener('click', hideOverlay);
    document.addEventListener('keydown', event => {
        const overlay = document.getElementById('refresh-overlay');
        if (event.key === 'Escape' && !overlay.hidden && !document.getElementById('overlay-close').hidden) hideOverlay();
    });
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
