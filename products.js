// Products page: browse products.json and, when served by `go run ./cmd/server`,
// flag bottles rare or keep, retire or restore them, and add bottles from the
// latest price list. Uses helpers from common.js.

const PRODUCT_ROW_LIMIT = 500;
let products = [];
let editable = false;
let priceListInfo = null;
const productFilters = { search: '', status: 'active', rare: 'all', category: 'all', size: 'all', sort: 'name' };
const PRODUCT_COLLATOR = new Intl.Collator();
const SIZE_PATTERN = /^(\d*\.?\d+)\s*(ml|l)$/i;

async function productsFetch(url, options) {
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

// Keeps well-formed entries only; products.json is edited by hand too.
function cleanProducts(list) {
    if (!Array.isArray(list)) return [];
    return list.slice(0, 20000).filter(p => p && typeof p === 'object' &&
        typeof p.code === 'string' && /^[0-9]{6}$/.test(p.code) && typeof p.name === 'string');
}

async function loadProducts() {
    setProductsStatus('Loading products…');
    try {
        const body = await productsFetch('/api/products');
        products = cleanProducts(body?.products);
        priceListInfo = body?.priceList && typeof body.priceList.quarter === 'string' ? body.priceList : null;
        editable = true;
        setProductsStatus('');
    } catch (error) {
        // A plain static server has no API: show products.json read-only.
        try {
            products = cleanProducts(await productsFetch('products.json'));
            editable = false;
            setProductsStatus('Read-only: start the local server (go run ./cmd/server) to edit products.');
        } catch (fallbackError) {
            products = [];
            setProductsStatus('products.json could not be loaded.', true);
        }
    }
    document.getElementById('add-section').hidden = !editable;
    document.getElementById('add-quarter').textContent = priceListInfo
        ? `from the ${priceListInfo.quarter} price list`
        : '(no price list found in price-lists/)';
    document.getElementById('add-search').disabled = !priceListInfo;
    populateProductMenus();
    renderProducts();
}

function setProductsStatus(message, isError = false) {
    const status = document.getElementById('products-status');
    status.textContent = message;
    status.className = isError ? 'status-error' : '';
}

function sizeMl(size) {
    const match = SIZE_PATTERN.exec(String(size || '').trim());
    if (!match) return Infinity;
    return Number(match[1]) * (match[2].toLowerCase() === 'l' ? 1000 : 1);
}

function fillProductMenu(id, allLabel, values, label) {
    const select = document.getElementById(id);
    const current = select.value || 'all';
    const all = document.createElement('option');
    all.value = 'all';
    all.textContent = allLabel;
    select.replaceChildren(all, ...values.map(value => {
        const option = document.createElement('option');
        option.value = value;
        option.textContent = label(value);
        return option;
    }));
    select.value = values.includes(current) ? current : 'all';
}

function populateProductMenus() {
    const distinct = field => [...new Set(products.map(p => p[field]).filter(v => typeof v === 'string' && v))].slice(0, 100);
    fillProductMenu('filter-category', 'All Categories', distinct('category').sort(), value => categoryLabel(value.slice(0, 60)));
    fillProductMenu('filter-size', 'All Sizes', distinct('size').sort((a, b) => (sizeMl(a) - sizeMl(b)) || a.localeCompare(b)), value => value.slice(0, 20));
}

function productMatches(p) {
    const f = productFilters;
    const retired = p.status === 'retired';
    if (f.status === 'active' && retired) return false;
    if (f.status === 'retired' && !retired) return false;
    if (f.rare === 'rare' && p.rare !== true) return false;
    if (f.rare === 'not' && p.rare === true) return false;
    if (f.category !== 'all' && p.category !== f.category) return false;
    if (f.size !== 'all' && p.size !== f.size) return false;
    if (f.search) {
        const words = f.search.toLowerCase().split(/\s+/).filter(Boolean);
        const text = `${p.name} ${p.code}`.toLowerCase();
        if (!words.every(word => text.includes(word))) return false;
    }
    return true;
}

const PRODUCT_SORTS = {
    name: (a, b) => PRODUCT_COLLATOR.compare(a.name, b.name) || a.code.localeCompare(b.code),
    code: (a, b) => a.code.localeCompare(b.code),
    'price-desc': (a, b) => (priceValue(b) ?? -1) - (priceValue(a) ?? -1) || PRODUCT_SORTS.name(a, b),
    'price-asc': (a, b) => (priceValue(a) ?? Infinity) - (priceValue(b) ?? Infinity) || PRODUCT_SORTS.name(a, b)
};

function priceValue(p) {
    return formatPrice(p.price) ? Number(p.price) : null;
}

function renderProducts() {
    const active = products.filter(p => p.status !== 'retired');
    document.getElementById('count-total').textContent = products.length.toLocaleString();
    document.getElementById('count-active').textContent = active.length.toLocaleString();
    document.getElementById('count-retired').textContent = (products.length - active.length).toLocaleString();
    document.getElementById('count-rare').textContent = active.filter(p => p.rare === true).length.toLocaleString();

    const sort = PRODUCT_SORTS[productFilters.sort] || PRODUCT_SORTS.name;
    const rows = products.filter(productMatches).sort(sort);
    document.getElementById('products-body').replaceChildren(...rows.slice(0, PRODUCT_ROW_LIMIT).map(productRow));
    document.getElementById('products-note').textContent = rows.length > PRODUCT_ROW_LIMIT
        ? `Showing ${PRODUCT_ROW_LIMIT} of ${rows.length.toLocaleString()} matches. Narrow the search to see the rest.`
        : `${rows.length.toLocaleString()} match${rows.length === 1 ? '' : 'es'}`;
}

function productRow(p) {
    const row = document.createElement('tr');
    if (p.status === 'retired') row.className = 'retired-row';
    const name = createTextElement('td', p.name, 'list-product');
    const details = [p.source, p.status === 'retired' && p.retired_on ? `retired ${p.retired_on}` : '']
        .filter(value => typeof value === 'string' && value).join(' · ');
    if (details) name.appendChild(createTextElement('div', details.slice(0, 120), 'product-code'));
    row.append(
        createTextElement('td', p.code, 'code-cell'),
        name,
        createTextElement('td', typeof p.size === 'string' ? p.size.slice(0, 20) : ''),
        createTextElement('td', typeof p.category === 'string' ? categoryLabel(p.category.slice(0, 60)) : ''),
        createTextElement('td', formatPrice(p.price) || '', 'list-number'),
        toggleCell(p, 'rare', 'Rare'),
        toggleCell(p, 'keep', 'Keep'),
        statusCell(p)
    );
    return row;
}

function toggleCell(p, field, label) {
    const cell = document.createElement('td');
    cell.className = 'toggle-cell';
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.checked = p[field] === true;
    box.disabled = !editable;
    box.setAttribute('aria-label', `${label}: ${p.name} (${p.code})`);
    box.addEventListener('change', () => editProduct(p.code, { [field]: box.checked }, box));
    cell.appendChild(box);
    return cell;
}

function statusCell(p) {
    const cell = document.createElement('td');
    const retired = p.status === 'retired';
    const button = createTextElement('button', retired ? 'Restore' : 'Retire', retired ? 'row-btn restore' : 'row-btn');
    button.type = 'button';
    button.disabled = !editable;
    button.title = retired ? 'Track this product on pulls again' : 'Stop requesting this product on pulls (kept in the file)';
    button.setAttribute('aria-label', `${retired ? 'Restore' : 'Retire'} ${p.name} (${p.code})`);
    button.addEventListener('click', () => editProduct(p.code, { retired: !retired }, button));
    cell.appendChild(button);
    return cell;
}

// Sends one change; on failure the row is redrawn from the last saved state.
async function editProduct(code, change, control) {
    control.disabled = true;
    try {
        const updated = await productsFetch(`/api/products/${encodeURIComponent(code)}`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(change)
        });
        const [clean] = cleanProducts([updated]);
        if (clean) products = products.map(p => (p.code === code ? clean : p));
        setProductsStatus(clean ? `Saved ${clean.name} (${clean.code}).` : 'Saved.');
    } catch (error) {
        setProductsStatus(`Not saved: ${error.message}`, true);
    }
    renderProducts();
}

async function searchPriceList(query) {
    const results = document.getElementById('add-results');
    const note = document.getElementById('add-note');
    const q = String(query || '').trim();
    if (q.length < 2) {
        results.replaceChildren();
        note.textContent = '';
        return;
    }
    try {
        const body = await productsFetch(`/api/pricelist?q=${encodeURIComponent(q.slice(0, 100))}`);
        if (String(document.getElementById('add-search').value || '').trim() !== q) return; // newer search pending
        const items = Array.isArray(body?.items) ? body.items : [];
        results.replaceChildren(...items.filter(it => typeof it?.code === 'string' && /^[0-9]{6}$/.test(it.code)).map(addRow));
        const total = Number(body?.total) || 0;
        note.textContent = total === 0
            ? 'No price-list bottles match that aren’t already in products.json.'
            : total > items.length ? `Showing ${items.length} of ${total} matches.` : `${total} match${total === 1 ? '' : 'es'}`;
    } catch (error) {
        results.replaceChildren();
        note.textContent = `Search failed: ${error.message}`;
    }
}

function addRow(it) {
    const row = document.createElement('li');
    row.className = 'add-row';
    const label = createTextElement('span', `${it.name} `, 'add-name');
    label.appendChild(createTextElement('span',
        [it.code, typeof it.size === 'string' ? it.size.slice(0, 20) : '', formatPrice(it.price) || ''].filter(Boolean).join(' · '),
        'product-code'));
    const add = createTextElement('button', 'Add', 'row-btn');
    const addRare = createTextElement('button', 'Add as rare', 'row-btn rare-btn');
    for (const [button, rare] of [[add, false], [addRare, true]]) {
        button.type = 'button';
        button.setAttribute('aria-label', `${rare ? 'Add as rare' : 'Add'}: ${it.name} (${it.code})`);
        button.addEventListener('click', () => addProduct(it.code, rare, row));
    }
    row.append(label, add, addRare);
    return row;
}

async function addProduct(code, rare, row) {
    row.querySelectorAll?.('button').forEach(button => { button.disabled = true; });
    try {
        const added = await productsFetch('/api/products', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ code, rare })
        });
        const [clean] = cleanProducts([added]);
        if (clean) products = [...products.filter(p => p.code !== code), clean];
        row.remove?.();
        setProductsStatus(clean
            ? `Added ${clean.name} (${clean.code})${clean.rare ? ' as rare' : ''}. It is included from the next pull.`
            : 'Added.');
        populateProductMenus();
        renderProducts();
    } catch (error) {
        setProductsStatus(`Not added: ${error.message}`, true);
        row.querySelectorAll?.('button').forEach(button => { button.disabled = false; });
    }
}

function debounceProducts(fn, ms) {
    let timer;
    return (...args) => {
        clearTimeout(timer);
        timer = setTimeout(() => fn(...args), ms);
    };
}

function startProductsPage() {
    const rerender = debounceProducts(renderProducts, 150);
    document.getElementById('filter-search').addEventListener('input', event => {
        productFilters.search = String(event.target.value || '').slice(0, 100);
        rerender();
    });
    for (const [id, key] of [['filter-status', 'status'], ['filter-rare', 'rare'], ['filter-category', 'category'],
        ['filter-size', 'size'], ['filter-sort', 'sort']]) {
        document.getElementById(id).addEventListener('change', event => {
            productFilters[key] = String(event.target.value || '');
            renderProducts();
        });
    }
    const search = debounceProducts(searchPriceList, 250);
    document.getElementById('add-search').addEventListener('input', event => search(event.target.value));
    setupSiteNav();
    loadProducts();
}

document.addEventListener('DOMContentLoaded', startProductsPage);
