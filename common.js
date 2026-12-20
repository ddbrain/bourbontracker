// Helpers shared by the map (app.js) and the store page (store.js). Loaded
// before them; kept out of the HTML so the Content-Security-Policy can forbid
// inline scripts.

// Price-list price as "$82.99", or null when missing or implausible.
function formatPrice(value) {
    const price = Number(value);
    if (!Number.isFinite(price) || price <= 0 || price > 100000) return null;
    return `$${price.toFixed(2)}`;
}

// Only link to absolute https URLs so a scraped value cannot inject javascript: or data: links.
function safeExternalUrl(value) {
    try {
        const url = new URL(String(value));
        return url.protocol === 'https:' ? url.href : null;
    } catch (error) {
        return null;
    }
}

// Build a DOM element whose text is set with textContent, never parsed as HTML.
// Inventory fields come from scraped third-party pages and APIs.
function createTextElement(tag, text, className, cssText) {
    const element = document.createElement(tag);
    if (className) element.className = className;
    if (cssText) element.style.cssText = cssText;
    if (text !== undefined) element.textContent = String(text);
    return element;
}

// Title-cases a price-list heading for display: "AMERICAN WHISKEY" -> "American Whiskey".
function categoryLabel(category) {
    return category.toLowerCase().replace(/\b[a-z]/g, letter => letter.toUpperCase());
}

// Loads the VA products file served next to the inventory files and returns
// a Map of product code to its current details. products.json is optional: if
// it is missing or malformed the map uses the details saved in each inventory
// item, so this never throws.
async function loadProductCatalog() {
    const catalog = new Map();
    try {
        const response = await fetch('products.json', { cache: 'no-cache' });
        if (!response.ok) return catalog;
        const products = await response.json();
        if (!Array.isArray(products)) return catalog;
        for (const product of products.slice(0, 20000)) {
            if (!product || typeof product !== 'object' || typeof product.code !== 'string' ||
                !/^[0-9]{6}$/.test(product.code)) {
                continue;
            }
            catalog.set(product.code, {
                price: product.price,
                rare: product.rare === true,
                size: typeof product.size === 'string' ? product.size.slice(0, 20) : undefined,
                category: typeof product.category === 'string' ? product.category.slice(0, 60) : undefined
            });
        }
    } catch (error) {
        console.warn('products.json not loaded; using inventory details:', error);
    }
    return catalog;
}

// Returns inventory with VA items' price, rare, size and category taken from
// the catalog when their code is listed. NC items are never changed.
function applyProductCatalog(inventory, catalog) {
    if (!catalog.size) return inventory;
    return inventory.map(item => {
        if (!item || item['bt.state'] !== 'VA') return item;
        const details = catalog.get(String(item['bt.productId']));
        if (!details) return item;
        const updated = { ...item, 'bt.rare': details.rare };
        if (formatPrice(details.price)) updated['bt.price'] = details.price;
        if (details.size) updated['bt.size'] = details.size;
        if (details.category) updated['bt.category'] = details.category;
        return updated;
    });
}

// Link to our own store page for an item's store, or null. The ID goes in
// the query string encoded, so any store ID (NC IDs are street addresses) is safe.
function storePageUrl(item) {
    const state = item?.['bt.state'];
    const id = String(item?.['bt.storeId'] ?? '');
    if ((state !== 'VA' && state !== 'NC') || !id || id.length > 120) return null;
    return `store.html?${new URLSearchParams({ state, id })}`;
}

// Header navigation: links at the top right, folded into a menu button on
// narrow screens (site-nav.css). The button opens and closes the menu; Escape,
// a click outside it or choosing a link closes it.
function setupSiteNav() {
    const toggle = document.getElementById('nav-toggle');
    const menu = document.getElementById('site-nav-menu');
    if (!toggle || !menu) return;
    const isOpen = () => toggle.getAttribute('aria-expanded') === 'true';
    const setOpen = open => toggle.setAttribute('aria-expanded', String(open));
    toggle.addEventListener('click', () => setOpen(!isOpen()));
    menu.addEventListener('click', event => {
        if (event.target?.closest?.('a')) setOpen(false);
    });
    document.addEventListener('keydown', event => {
        if (event.key === 'Escape' && isOpen()) {
            setOpen(false);
            toggle.focus?.();
        }
    });
    document.addEventListener('click', event => {
        if (isOpen() && event.target !== toggle && !toggle.contains?.(event.target) && !menu.contains?.(event.target)) {
            setOpen(false);
        }
    });
}
