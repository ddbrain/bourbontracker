// Cask Watch map application. Kept out of index.html so the page's
// Content-Security-Policy can forbid inline scripts and event handler attributes.
let map;
let markers = [];
let infoWindow;
let allInventory = [];
// Lookup tables keyed by inventory fields use null-prototype objects so a
// product ID such as "__proto__" is an ordinary key, not Object.prototype.
let allProducts = Object.create(null); // productId -> product info
let selectedProducts = new Set();
let selectedRegion = 'all';
let selectedListing = 'all';
// Detail filters (VA only: NC items have no price, category or rare flag).
let rareOnly = false;
let selectedCategory = 'all';
let selectedSize = 'all';
let priceMin = null; // dollars, or null for no limit
let priceMax = null;
let regionInitialized = false;
let inventoryRequest = 0;
const REGION_STORAGE_KEY = 'bt-region';
const DETAIL_CONTROLS = ['rare-only', 'category-select', 'size-select', 'price-min', 'price-max'];
let currentView = 'map'; // 'map' or 'list'
let listSort = 'product';
let lastFiltered = []; // what the current filters show, for the list view
const LIST_LIMIT = 1000; // rows drawn at once; the rest are counted
const VIEW_STORAGE_KEY = 'bt-view';
// Zip code search: the zip is looked up in zip-centroids.json (Census ZCTA
// centroids) served with the page, so it never leaves the browser.
let searchOrigin = null; // { zip, lat, lon } once a zip code is found
let searchRadius = null; // miles, or null for any distance
let zipCentroids = null; // promise of a Map of zip -> [lat, lon]
let zipRequest = 0;
const KM_PER_MILE = 1.609344;

// Region centers for distance calculation
const REGION_CENTERS = {
    'VA': { lat: 37.5407, lng: -78.4364 },
    'NC': { lat: 35.7796, lng: -78.6382 }
};

// Calculate distance between two points using Haversine formula
function calculateDistance(lat1, lon1, lat2, lon2) {
    const R = 6371; // Earth's radius in kilometers
    const dLat = (lat2 - lat1) * Math.PI / 180;
    const dLon = (lon2 - lon1) * Math.PI / 180;
    const a = Math.sin(dLat/2) * Math.sin(dLat/2) +
              Math.cos(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) *
              Math.sin(dLon/2) * Math.sin(dLon/2);
    const c = 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1-a));
    return R * c;
}

// Detect user's location and set default region
async function setDefaultRegionByLocation() {
    if (regionInitialized) {
        return;
    }

    try {
        let storedRegion = null;
        try {
            storedRegion = localStorage.getItem(REGION_STORAGE_KEY);
        } catch (storageError) {
            console.log('Could not read saved region:', storageError.message);
        }

        if (storedRegion === 'VA' || storedRegion === 'NC' || storedRegion === 'all') {
            selectedRegion = storedRegion;
            const regionSelect = document.getElementById('region-select');
            if (regionSelect) {
                regionSelect.value = storedRegion;
            }
            updateListingVisibility(selectedRegion);
            regionInitialized = true;
            return;
        }

        // Use ipapi.co free IP geolocation service
        const response = await fetch('https://ipapi.co/json/', { signal: AbortSignal.timeout(3000) });
        if (!response.ok) throw new Error('Geolocation failed');

        const data = await response.json();
        const userLat = data.latitude;
        const userLon = data.longitude;

        // Calculate distance to each region
        let closestRegion = 'all';
        let minDistance = Infinity;

        for (const [region, center] of Object.entries(REGION_CENTERS)) {
            const distance = calculateDistance(userLat, userLon, center.lat, center.lng);
            if (distance < minDistance) {
                minDistance = distance;
                closestRegion = region;
            }
        }

        // A manual region choice made during location lookup takes precedence.
        if (regionInitialized) return;
        selectedRegion = closestRegion;
        const regionSelect = document.getElementById('region-select');
        if (regionSelect) {
            regionSelect.value = closestRegion;
        }
        try {
            localStorage.setItem(REGION_STORAGE_KEY, closestRegion);
        } catch (storageError) {
            console.log('Could not save selected region:', storageError.message);
        }

        // Auto-select "Allocation" filter for NC users
        if (closestRegion === 'NC') {
            selectedListing = 'Allocation';
            const listingSelect = document.getElementById('listing-select');
            if (listingSelect) {
                listingSelect.value = 'Allocation';
            }
            console.log(`Auto-selected region: ${closestRegion} with Allocation filter (${minDistance.toFixed(0)}km away)`);
        } else {
            selectedListing = 'all';
            const listingSelect = document.getElementById('listing-select');
            if (listingSelect) {
                listingSelect.value = 'all';
            }
            console.log(`Auto-selected region: ${closestRegion} (${minDistance.toFixed(0)}km away)`);
        }
        updateListingVisibility(closestRegion);
        regionInitialized = true;
    } catch (error) {
        // Silently fail - keep default 'all' if geolocation doesn't work
        console.log('Could not detect location, showing all regions:', error.message);
        updateListingVisibility(selectedRegion);
        regionInitialized = true;
    }
}

function initMap() {
    // Center on Virginia
    map = new google.maps.Map(document.getElementById('map'), {
        zoom: 7,
        center: { lat: 37.5407, lng: -78.4364 },
        mapTypeControl: true,
        mapTypeControlOptions: {
            style: google.maps.MapTypeControlStyle.DROPDOWN_MENU,
            position: google.maps.ControlPosition.TOP_RIGHT
        },
        streetViewControl: false,
        fullscreenControl: true
    });

    infoWindow = new google.maps.InfoWindow();

    // Load inventory data
    loadInventory();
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

async function loadInventory() {
    const request = ++inventoryRequest;
    let loaded = false;
    document.getElementById('listing-select').disabled = true;
    DETAIL_CONTROLS.forEach(id => { document.getElementById(id).disabled = true; });
    document.getElementById('selected-products').hidden = true;
    document.getElementById('loading').style.display = 'block';
    document.getElementById('error').hidden = true;
    document.getElementById('empty-results').hidden = true;
    document.getElementById('product-search').disabled = true;
    document.querySelectorAll('.filter-buttons button').forEach(button => button.disabled = true);
    closeDropdown();
    if (infoWindow) infoWindow.close();
    // Do not show the previous region's stock while fetching its replacement.
    markers.forEach(marker => marker.setMap(null));
    markers = [];
    allInventory = [];
    updateStats([]);
    try {
        // Set default region based on user's location first
        await setDefaultRegionByLocation();
        if (request !== inventoryRequest) return;

        // Load inventory based on selected region. The files change after
        // every tracker run, so always ask the server whether they changed
        // instead of reusing a cached copy.
        const fetchInventory = (file) => fetch(file, { cache: 'no-cache' });
        let inventory = [];

        if (selectedRegion === 'all') {
            // Load both VA and NC inventories
            const [vaResponse, ncResponse] = await Promise.all([
                fetchInventory('inventory-va.json'),
                fetchInventory('inventory-nc.json')
            ]);

            if (!vaResponse.ok && !ncResponse.ok) {
                throw new Error('Failed to load inventory files');
            }

            const vaInventory = vaResponse.ok ? await vaResponse.json() : [];
            const ncInventory = ncResponse.ok ? await ncResponse.json() : [];

            inventory = [...vaInventory, ...ncInventory];
        } else if (selectedRegion === 'VA') {
            const response = await fetchInventory('inventory-va.json');
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            inventory = await response.json();
        } else if (selectedRegion === 'NC') {
            const response = await fetchInventory('inventory-nc.json');
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            inventory = await response.json();
        }

        if (request !== inventoryRequest) return;
        if (selectedRegion !== 'NC') {
            // VA details (price, rare, size, category) are kept current in products.json.
            const catalog = await loadProductCatalog();
            if (request !== inventoryRequest) return;
            inventory = applyProductCatalog(inventory, catalog);
        }
        allInventory = inventory;
        populateDetailSelectors(inventory);
        populateProductSelector(inventory);
        // Keep only selections that exist in the newly loaded region.
        selectedProducts = new Set([...selectedProducts].filter(id => allProducts[id]));
        updateSelectedProductsDisplay();
        applyFilters();
        loaded = true;
    } catch (error) {
        if (request !== inventoryRequest) return;
        console.error('Error loading inventory:', error);
        showError('Inventory could not be loaded. Try again or choose another region.');
    } finally {
        if (request === inventoryRequest) {
            document.getElementById('loading').style.display = 'none';
            document.getElementById('product-search').disabled = !loaded;
            document.getElementById('listing-select').disabled = !loaded;
            DETAIL_CONTROLS.forEach(id => { document.getElementById(id).disabled = !loaded; });
            document.getElementById('selected-products').hidden = !loaded;
            document.querySelectorAll('.filter-buttons button').forEach(button => button.disabled = !loaded);
        }
    }
}

function retryInventory() {
    // In list-only mode there is no map to wait for.
    if (map || document.getElementById('view-map-button').disabled) loadInventory();
    else window.location.reload();
}

function resetFilters() {
    selectedListing = 'all';
    document.getElementById('listing-select').value = 'all';
    clearDetailFilters();
    clearLocationFilter();
    updateProductList();
    clearProductFilter();
}

function populateProductSelector(inventory) {
    // Calculate products from ALL inventory (unfiltered)
    const products = Object.create(null);
    inventory.forEach(item => {
        const productId = item['bt.productId'];
        const productName = item['bt.productName'];
        if (!products[productId]) {
            products[productId] = { name: productName, count: 0, quantity: 0 };
        }
        products[productId].count++;
        products[productId].quantity += item['bt.quantity'];
    });

    // Store globally
    allProducts = products;

    // Set up search input (only once)
    const searchInput = document.getElementById('product-search');
    if (!searchInput.hasAttribute('data-initialized')) {
        searchInput.addEventListener('input', handleProductSearch);
        searchInput.addEventListener('click', handleProductSearch);
        searchInput.addEventListener('keydown', (event) => {
            if (event.key === 'ArrowDown') {
                event.preventDefault();
                handleProductSearch({ target: searchInput });
                const firstOption = document.querySelector('#product-dropdown input')
                    || document.querySelector('#product-dropdown button');
                firstOption?.focus();
            }
        });
        document.getElementById('product-filter-container').addEventListener('focusout', (event) => {
            if (!event.currentTarget.contains(event.relatedTarget)) closeDropdown();
        });
        searchInput.setAttribute('data-initialized', 'true');

        // Close dropdown when clicking outside or pressing Escape
        document.addEventListener('click', (e) => {
            const dropdown = document.getElementById('product-dropdown');
            const container = document.getElementById('product-filter-container');

            if (!container.contains(e.target) && dropdown.style.display === 'block') {
                closeDropdown();
            }
        });

        document.addEventListener('keydown', (e) => {
            if (e.key === 'Escape') {
                closeDropdown(true);
            }
        });
    }

    // Update product list based on current filters
    updateProductList();
}

function updateProductList() {
    // Get filtered inventory based on region and listing type (but NOT product filter)
    let filtered = allInventory;

    if (selectedRegion !== 'all') {
        filtered = filtered.filter(item =>
            item['bt.state'] === selectedRegion
        );
    }

    if (selectedListing !== 'all' && selectedRegion === 'NC') {
        filtered = filtered.filter(item =>
            item['bt.listingType'] === selectedListing
        );
    }

    if (selectedRegion !== 'NC' && detailFiltersActive()) {
        filtered = filtered.filter(matchesDetailFilters);
    }
    filtered = filtered.filter(matchesLocation);

    // Calculate products from filtered inventory
    const filteredProducts = Object.create(null);
    filtered.forEach(item => {
        const productId = item['bt.productId'];
        const productName = item['bt.productName'];
        if (!filteredProducts[productId]) {
            filteredProducts[productId] = { name: productName, count: 0, quantity: 0 };
        }
        filteredProducts[productId].count++;
        filteredProducts[productId].quantity += item['bt.quantity'];
    });

    // Store filtered products globally for search
    window.filteredProducts = filteredProducts;

    // Update placeholder
    const searchInput = document.getElementById('product-search');
    const productCount = Object.keys(filteredProducts).length;
    searchInput.placeholder = `Search ${productCount} product${productCount !== 1 ? 's' : ''}…`;

    // Refresh the dropdown if it's open
    if (document.getElementById('product-dropdown').style.display === 'block') {
        handleProductSearch({ target: searchInput });
    }
}

function closeDropdown(restoreFocus = false) {
    const dropdown = document.getElementById('product-dropdown');
    const search = document.getElementById('product-search');
    if (restoreFocus && dropdown.contains(document.activeElement)) search.focus();
    dropdown.style.display = 'none';
    search.setAttribute('aria-expanded', 'false');
}

function handleProductSearch(e) {
    const searchText = e.target.value.toLowerCase();
    const dropdown = document.getElementById('product-dropdown');

    // Use filteredProducts (based on region/listing filters) instead of allProducts
    const productsToSearch = window.filteredProducts || allProducts;

    // Filter products based on search text
    const filtered = Object.entries(productsToSearch).filter(([productId, info]) => {
        const searchableText = `${info.name} ${productId}`.toLowerCase();
        return searchableText.includes(searchText);
    });

    // Sort by quantity (most popular first)
    filtered.sort((a, b) => b[1].quantity - a[1].quantity);

    // Keep the panel open for empty searches so there is useful feedback.
    dropdown.innerHTML = '';

    // Add header with done button
    const header = document.createElement('div');
    header.className = 'dropdown-header';

    const headerText = document.createElement('span');
    headerText.className = 'dropdown-header-text';
    headerText.textContent = `Select products (${selectedProducts.size} selected)`;

    const doneBtn = document.createElement('button');
    doneBtn.className = 'dropdown-done-btn';
    doneBtn.textContent = 'Done';
    doneBtn.onclick = (e) => {
        e.stopPropagation();
        closeDropdown(true);
    };

    header.appendChild(headerText);
    header.appendChild(doneBtn);
    dropdown.appendChild(header);

    // Add product options
    filtered.forEach(([productId, info]) => {
        const option = document.createElement('label');
        option.className = 'product-option';
        option.dataset.productId = productId;

        const checkbox = document.createElement('input');
        checkbox.type = 'checkbox';
        checkbox.checked = selectedProducts.has(productId);
        checkbox.onchange = () => {
            toggleProduct(productId);
        };

        const label = document.createElement('span');
        label.className = 'product-option-label';
        label.textContent = `${info.name} (${info.quantity} bottle${info.quantity !== 1 ? 's' : ''} at ${info.count} location${info.count !== 1 ? 's' : ''})`;

        option.appendChild(checkbox);
        option.appendChild(label);

        dropdown.appendChild(option);
    });
    if (filtered.length === 0) {
        const empty = document.createElement('p');
        empty.className = 'search-empty';
        empty.setAttribute('role', 'status');
        empty.textContent = 'No matching products. Try another name or product ID.';
        dropdown.appendChild(empty);
    }
    dropdown.style.display = 'block';
    document.getElementById('product-search').setAttribute('aria-expanded', 'true');
}

function toggleProduct(productId) {
    if (selectedProducts.has(productId)) {
        selectedProducts.delete(productId);
    } else {
        selectedProducts.add(productId);
    }
    updateSelectedProductsDisplay();

    // Update the count in the dropdown header if it exists
    const dropdown = document.getElementById('product-dropdown');
    const headerText = dropdown.querySelector('.dropdown-header-text');
    if (headerText) {
        headerText.textContent = `Select products (${selectedProducts.size} selected)`;
    }

    // Update checkbox state in the dropdown
    const option = Array.from(dropdown.querySelectorAll('.product-option'))
        .find(option => option.dataset.productId === productId);
    if (option) {
        const checkbox = option.querySelector('input[type="checkbox"]');
        if (checkbox) {
            checkbox.checked = selectedProducts.has(productId);
        }
    }

    applyFilters();
}

function updateSelectedProductsDisplay() {
    const container = document.getElementById('selected-products');
    container.innerHTML = '';

    if (selectedProducts.size === 0) {
        return;
    }

    selectedProducts.forEach(productId => {
        const info = allProducts[productId];
        if (!info) return;
        const chip = document.createElement('div');
        chip.className = 'product-chip';

        const name = document.createElement('span');
        name.textContent = info.name;

        const remove = document.createElement('button');
        remove.type = 'button';
        remove.setAttribute('aria-label', `Remove ${info.name}`);
        remove.className = 'product-chip-remove';
        remove.textContent = '×';
        remove.onclick = () => {
            toggleProduct(productId);
            const nextRemove = container.querySelector('button');
            (nextRemove || document.getElementById('product-search')).focus();
        };

        chip.appendChild(name);
        chip.appendChild(remove);
        container.appendChild(chip);
    });
}

async function filterByRegion() {
    const select = document.getElementById('region-select');
    const newRegion = select.value;

    // If changing to a different region, reload inventory
    if (newRegion !== selectedRegion) {
        selectedRegion = newRegion;
        regionInitialized = true;
        document.getElementById('product-search').value = '';
        try {
            localStorage.setItem(REGION_STORAGE_KEY, newRegion);
        } catch (storageError) {
            console.log('Could not save selected region:', storageError.message);
        }
        selectedListing = 'all';
        const listingSelect = document.getElementById('listing-select');
        if (listingSelect) {
            listingSelect.value = 'all';
        }
        updateListingVisibility(newRegion);
        document.getElementById('loading').style.display = 'block';
        await loadInventory();
    }
}

function updateListingVisibility(region) {
    const listingFilter = document.getElementById('listing-filter');
    if (!listingFilter) {
        return;
    }
    listingFilter.hidden = region !== 'NC';
    const detailFilters = document.getElementById('detail-filters');
    if (detailFilters) detailFilters.hidden = region === 'NC';
}

function filterByListing() {
    const select = document.getElementById('listing-select');
    selectedListing = select.value;
    updateProductList(); // Update available products based on listing type
    applyFilters();
}

// Parses a price box: a finite number from 0 to 100000, else null (no limit).
function parsePriceInput(value) {
    const text = String(value ?? '').trim();
    if (!text) return null;
    const number = Number(text);
    return Number.isFinite(number) && number >= 0 && number <= 100000 ? number : null;
}

function loadZipCentroids() {
    if (!zipCentroids) {
        zipCentroids = fetch('zip-centroids.json', { cache: 'no-cache' })
            .then(response => (response.ok ? response.json() : {}))
            .then(data => {
                const table = new Map();
                if (!data || typeof data !== 'object' || Array.isArray(data)) return table;
                for (const [zip, point] of Object.entries(data).slice(0, 50000)) {
                    if (!/^[0-9]{5}$/.test(zip) || !Array.isArray(point) || point.length !== 2) continue;
                    const [lat, lon] = point;
                    if (Number.isFinite(lat) && Number.isFinite(lon) &&
                        Math.abs(lat) <= 90 && Math.abs(lon) <= 180) {
                        table.set(zip, [lat, lon]);
                    }
                }
                return table;
            })
            .catch(error => {
                console.warn('zip-centroids.json not loaded:', error);
                zipCentroids = null; // try again next time
                return new Map();
            });
    }
    return zipCentroids;
}

// Miles from the searched zip code to an item's store, or null.
function distanceMiles(item) {
    const location = item?.['geo.location'];
    if (!searchOrigin || !location || !Number.isFinite(location.lat) || !Number.isFinite(location.lon)) return null;
    return calculateDistance(searchOrigin.lat, searchOrigin.lon, location.lat, location.lon) / KM_PER_MILE;
}

function setZipStatus(message, invalid) {
    document.getElementById('zip-status').textContent = message;
    document.getElementById('zip-input').setAttribute('aria-invalid', invalid ? 'true' : 'false');
}

async function filterByLocation() {
    const request = ++zipRequest;
    const zip = String(document.getElementById('zip-input').value ?? '').trim();
    const radius = Number(document.getElementById('radius-select').value);
    searchRadius = Number.isFinite(radius) && radius > 0 ? radius : null;
    if (!zip) {
        searchOrigin = null;
        setZipStatus('', false);
    } else if (!/^[0-9]{5}$/.test(zip)) {
        searchOrigin = null;
        setZipStatus(zip.length < 5 && /^[0-9]*$/.test(zip) ? '' : 'Enter a 5-digit zip code', zip.length >= 5 || /[^0-9]/.test(zip));
    } else if (searchOrigin?.zip !== zip) {
        const table = await loadZipCentroids();
        if (request !== zipRequest) return;
        const point = table.get(zip);
        searchOrigin = point ? { zip, lat: point[0], lon: point[1] } : null;
        setZipStatus(point ? '' : 'Zip code not found (VA, NC and nearby only)', !point);
        if (point && listSort === 'product') {
            listSort = 'distance';
            document.getElementById('list-sort').value = 'distance';
        }
    }
    if (!searchOrigin && listSort === 'distance') {
        listSort = 'product';
        document.getElementById('list-sort').value = 'product';
    }
    document.getElementById('list-distance-header').hidden = !searchOrigin;
    updateProductList();
    applyFilters();
}

function clearLocationFilter() {
    zipRequest++;
    searchOrigin = null;
    searchRadius = null;
    document.getElementById('zip-input').value = '';
    document.getElementById('radius-select').value = 'any';
    document.getElementById('list-distance-header').hidden = true;
    setZipStatus('', false);
    if (listSort === 'distance') {
        listSort = 'product';
        document.getElementById('list-sort').value = 'product';
    }
}

// True when no zip search is active, or the item's store is within the radius.
function matchesLocation(item) {
    if (!searchOrigin || searchRadius === null) return true;
    const miles = distanceMiles(item);
    return miles !== null && miles <= searchRadius;
}

function detailFiltersActive() {
    return rareOnly || selectedCategory !== 'all' || selectedSize !== 'all' || priceMin !== null || priceMax !== null;
}

// True when an item passes the rare, category and price filters. Items
// without a price are hidden while either price limit is set.
function matchesDetailFilters(item) {
    if (rareOnly && item['bt.rare'] !== true) return false;
    if (selectedCategory !== 'all' && item['bt.category'] !== selectedCategory) return false;
    if (selectedSize !== 'all' && item['bt.size'] !== selectedSize) return false;
    if (priceMin !== null || priceMax !== null) {
        const price = item['bt.price'];
        if (!formatPrice(price)) return false;
        if (priceMin !== null && price < priceMin) return false;
        if (priceMax !== null && price > priceMax) return false;
    }
    return true;
}

// Title-cases a price-list heading for display: "AMERICAN WHISKEY" -> "American Whiskey".
function categoryLabel(category) {
    return category.toLowerCase().replace(/\b[a-z]/g, letter => letter.toUpperCase());
}

// Bottle size in ml for sorting ("750ml" -> 750, "1.75L" -> 1750), else Infinity.
function sizeInMl(size) {
    const match = /^(\d*\.?\d+)\s*(ml|l)$/i.exec(size.trim());
    if (!match) return Infinity;
    return Number(match[1]) * (match[2].toLowerCase() === 'l' ? 1000 : 1);
}

// Collects the distinct string values of an inventory field (at most 100).
function distinctValues(inventory, field) {
    const values = new Set();
    for (const item of inventory) {
        const value = item?.[field];
        if (typeof value === 'string' && value && values.size < 100) values.add(value);
    }
    return values;
}

// Replaces a menu's options with "all" plus the given values, set as text.
function fillMenu(select, allLabel, values, label) {
    const all = document.createElement('option');
    all.value = 'all';
    all.textContent = allLabel;
    const options = values.map(value => {
        const option = document.createElement('option');
        option.value = value;
        option.textContent = label(value);
        return option;
    });
    select.replaceChildren(all, ...options);
}

// Fills the category and size menus from the loaded inventory, keeping the
// current choices when they still exist.
function populateDetailSelectors(inventory) {
    const categories = distinctValues(inventory, 'bt.category');
    if (!categories.has(selectedCategory)) selectedCategory = 'all';
    const categorySelect = document.getElementById('category-select');
    fillMenu(categorySelect, 'All Categories', [...categories].sort(), categoryLabel);
    categorySelect.value = selectedCategory;

    const sizes = distinctValues(inventory, 'bt.size');
    if (!sizes.has(selectedSize)) selectedSize = 'all';
    const sizeSelect = document.getElementById('size-select');
    fillMenu(sizeSelect, 'All Sizes',
        [...sizes].sort((a, b) => (sizeInMl(a) - sizeInMl(b)) || a.localeCompare(b)),
        size => size);
    sizeSelect.value = selectedSize;
}

function filterByDetails() {
    rareOnly = document.getElementById('rare-only').checked === true;
    selectedCategory = document.getElementById('category-select').value || 'all';
    selectedSize = document.getElementById('size-select').value || 'all';
    const minInput = document.getElementById('price-min');
    const maxInput = document.getElementById('price-max');
    priceMin = parsePriceInput(minInput.value);
    priceMax = parsePriceInput(maxInput.value);
    for (const input of [minInput, maxInput]) {
        const invalid = String(input.value ?? '').trim() !== '' && parsePriceInput(input.value) === null;
        input.setAttribute('aria-invalid', invalid ? 'true' : 'false');
    }
    updateProductList();
    applyFilters();
}

function clearDetailFilters() {
    rareOnly = false;
    selectedCategory = 'all';
    selectedSize = 'all';
    priceMin = null;
    priceMax = null;
    document.getElementById('rare-only').checked = false;
    document.getElementById('category-select').value = 'all';
    document.getElementById('size-select').value = 'all';
    for (const id of ['price-min', 'price-max']) {
        const input = document.getElementById(id);
        input.value = '';
        input.setAttribute('aria-invalid', 'false');
    }
}

function applyFilters() {
    let filtered = allInventory;

    // Filter by region
    if (selectedRegion !== 'all') {
        filtered = filtered.filter(item =>
            item['bt.state'] === selectedRegion
        );
    }

    // Filter by listing type
    if (selectedListing !== 'all') {
        filtered = filtered.filter(item =>
            item['bt.listingType'] === selectedListing
        );
    }

    // Filter by rare flag, category and price
    if (selectedRegion !== 'NC' && detailFiltersActive()) {
        filtered = filtered.filter(matchesDetailFilters);
    }

    // Filter by distance from the searched zip code
    filtered = filtered.filter(matchesLocation);

    // Filter by product
    if (selectedProducts.size > 0) {
        filtered = filtered.filter(item =>
            selectedProducts.has(item['bt.productId'])
        );
    }

    lastFiltered = filtered;
    displayInventory(filtered);
    renderList();
    updateStats(filtered);
    document.getElementById('empty-results').hidden = filtered.length > 0
        || !document.getElementById('error').hidden;
}

function selectAllProducts() {
    const searchText = document.getElementById('product-search').value.toLowerCase();

    // Use filteredProducts (based on region/listing filters)
    const productsToSearch = window.filteredProducts || allProducts;

    // Get filtered products based on current search
    const filtered = Object.entries(productsToSearch).filter(([productId, info]) => {
        const searchableText = `${info.name} ${productId}`.toLowerCase();
        return searchableText.includes(searchText);
    });

    // Add all filtered products to selection
    filtered.forEach(([productId]) => {
        selectedProducts.add(productId);
    });

    updateSelectedProductsDisplay();
    handleProductSearch({ target: document.getElementById('product-search') });
    applyFilters();
}

function clearProductFilter() {
    selectedProducts.clear();
    document.getElementById('product-search').value = '';
    closeDropdown();
    updateSelectedProductsDisplay();
    applyFilters();
}

// Sort keys for the list view, sorted ascending (null = product name only).
// Ties fall back to product name, then store number.
const LIST_SORTS = {
    product: null,
    'price-desc': item => -(priceOf(item) ?? -1), // unpriced last
    'price-asc': item => priceOf(item) ?? Infinity,
    quantity: item => -(Number(item['bt.quantity']) || 0),
    store: null,
    distance: item => distanceMiles(item) ?? Infinity
};
// Intl.Collator is several times faster than localeCompare on large lists.
const NAME_COLLATOR = new Intl.Collator();
const STORE_COLLATOR = new Intl.Collator(undefined, { numeric: true });
let sortCache = { source: null, sort: null, rows: [] };

function compareStores(a, b) {
    return STORE_COLLATOR.compare(String(a['bt.storeId']), String(b['bt.storeId']));
}

function priceOf(item) {
    return formatPrice(item['bt.price']) ? item['bt.price'] : null;
}

// Sorts the filtered inventory, computing each row's key once. The result is
// reused until the filters or the sort change.
function sortedForList(inventory) {
    if (sortCache.source === inventory && sortCache.sort === listSort) return sortCache.rows;
    const keyOf = LIST_SORTS[listSort] || null;
    const byStore = listSort === 'store';
    const rows = inventory.map(item => ({ item, key: keyOf ? keyOf(item) : 0, name: String(item['bt.productName']) }));
    rows.sort((a, b) => (a.key - b.key)
        || (byStore && compareStores(a.item, b.item))
        || NAME_COLLATOR.compare(a.name, b.name)
        || compareStores(a.item, b.item));
    sortCache = { source: inventory, sort: listSort, rows: rows.map(row => row.item) };
    return sortCache.rows;
}

// Runs fn once typing pauses, so each keystroke doesn't refilter everything.
function debounce(fn, ms) {
    let timer;
    return (...args) => {
        clearTimeout(timer);
        timer = setTimeout(() => fn(...args), ms);
    };
}

// Draws one table row per product at a store. All values are set as text.
function renderList() {
    const body = document.getElementById('list-body');
    const note = document.getElementById('list-note');
    if (currentView !== 'list') {
        body.replaceChildren();
        return;
    }
    const rows = sortedForList(lastFiltered);
    const shown = rows.slice(0, LIST_LIMIT);
    body.replaceChildren(...shown.map(item => {
        const row = document.createElement('tr');
        const product = createTextElement('td', item['bt.productName'], 'list-product');
        if (item['bt.rare'] === true) product.appendChild(createTextElement('span', 'Rare', 'rare-tag'));
        const store = document.createElement('td');
        const storeLabel = item['bt.state'] === 'NC' && item['bt.county']
            ? `#${item['bt.storeId']} (${item['bt.county']} Co., NC)`
            : `#${item['bt.storeId']}`;
        const storeUrl = safeExternalUrl(item['bt.storeurl']);
        if (storeUrl) {
            const link = createTextElement('a', storeLabel);
            link.href = storeUrl;
            link.target = '_blank';
            link.rel = 'noopener noreferrer';
            store.appendChild(link);
        } else {
            store.textContent = storeLabel;
        }
        row.append(
            product,
            createTextElement('td', typeof item['bt.size'] === 'string' ? item['bt.size'].slice(0, 20) : ''),
            createTextElement('td', formatPrice(item['bt.price']) || '', 'list-number'),
            createTextElement('td', String(Number(item['bt.quantity']) || 0), 'list-number'),
            store
        );
        if (searchOrigin) {
            const miles = distanceMiles(item);
            row.appendChild(createTextElement('td', miles === null ? '' : `${miles.toFixed(1)} mi`, 'list-number'));
        }
        return row;
    }));
    note.textContent = rows.length > LIST_LIMIT
        ? `Showing the first ${LIST_LIMIT.toLocaleString()} of ${rows.length.toLocaleString()} rows. Narrow the filters to see the rest.`
        : `${rows.length.toLocaleString()} row${rows.length === 1 ? '' : 's'}`;
}

function setView(view, remember = true) {
    currentView = view === 'list' || document.getElementById('view-map-button').disabled ? 'list' : 'map';
    if (remember) {
        try {
            localStorage.setItem(VIEW_STORAGE_KEY, currentView);
        } catch (storageError) {
            console.log('Could not save view:', storageError.message);
        }
    }
    document.getElementById('map').hidden = currentView !== 'map';
    document.getElementById('list-view').hidden = currentView !== 'list';
    document.getElementById('view-map-button').setAttribute('aria-pressed', String(currentView === 'map'));
    document.getElementById('view-list-button').setAttribute('aria-pressed', String(currentView === 'list'));
    if (infoWindow && currentView === 'list') infoWindow.close();
    renderList();
    if (currentView === 'map' && map && markers.length > 0) {
        // The map was hidden; refit it to the markers now that it has a size.
        const bounds = new google.maps.LatLngBounds();
        markers.forEach(marker => bounds.extend(marker.getPosition()));
        map.fitBounds(bounds);
    }
}

function sortList() {
    const value = document.getElementById('list-sort').value;
    listSort = Object.hasOwn(LIST_SORTS, value) && (value !== 'distance' || searchOrigin) ? value : 'product';
    document.getElementById('list-sort').value = listSort;
    renderList();
}

function displayInventory(inventory) {
    if (!map) return;
    if (infoWindow) infoWindow.close();
    // Clear existing markers
    markers.forEach(marker => marker.setMap(null));
    markers = [];

    // Group inventory by store location
    const storeGroups = Object.create(null);

    inventory.forEach(item => {
        const lat = item['geo.location'].lat;
        const lon = item['geo.location'].lon;
        const key = `${lat},${lon}`;

        if (!storeGroups[key]) {
            storeGroups[key] = {
                lat: lat,
                lon: lon,
                storeId: item['bt.storeId'],
                state: item['bt.state'],
                county: item['bt.county'],
                items: []
            };
        }
        storeGroups[key].items.push(item);
    });

    // Create markers
    Object.values(storeGroups).forEach(store => {
        const totalQuantity = store.items.reduce((sum, item) => sum + item['bt.quantity'], 0);

        // Marker color based on total quantity
        let markerColor = 'red';
        if (totalQuantity > 10) markerColor = 'green';
        else if (totalQuantity > 5) markerColor = 'orange';

        const marker = new google.maps.Marker({
            position: { lat: store.lat, lng: store.lon },
            map: map,
            title: `Store ${store.storeId} - ${store.items.length} product(s)`,
            icon: `https://maps.google.com/mapfiles/ms/icons/${markerColor}-dot.png`
        });

        marker.addListener('click', () => {
            showInfoWindow(marker, store);
        });

        markers.push(marker);
    });

    // Fit map to markers
    if (markers.length > 0) {
        const bounds = new google.maps.LatLngBounds();
        markers.forEach(marker => bounds.extend(marker.getPosition()));
        map.fitBounds(bounds);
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

// Only link to absolute https URLs so a scraped value cannot inject javascript: or data: links.
function safeExternalUrl(value) {
    try {
        const url = new URL(String(value));
        return url.protocol === 'https:' ? url.href : null;
    } catch (error) {
        return null;
    }
}

// Price-list price as "$82.99", or null when missing or implausible.
function formatPrice(value) {
    const price = Number(value);
    if (!Number.isFinite(price) || price <= 0 || price > 100000) return null;
    return `$${price.toFixed(2)}`;
}

function showInfoWindow(marker, store) {
    const content = createTextElement('div', undefined, 'info-window');
    content.appendChild(createTextElement('h3', `Store #${store.storeId}`));

    // Show state/county for NC stores
    if (store.state === 'NC' && store.county) {
        content.appendChild(createTextElement('p', `${store.county} County, ${store.state}`, '',
            'color: #526570; font-size: 14px; margin: 5px 0 15px 0;'));
    }

    store.items.forEach(item => {
        const quantity = Number(item['bt.quantity']);
        const quantityClass = quantity > 5 ? 'quantity-high' :
                             quantity > 2 ? 'quantity-medium' : 'quantity-low';

        const entry = createTextElement('div', undefined, '',
            'margin: 15px 0; padding: 10px 0; border-top: 2px solid #ecf0f1;');
        const title = createTextElement('div', item['bt.productName'], '',
            'font-weight: 600; color: #2c3e50; margin-bottom: 8px;');
        if (item['bt.rare'] === true) {
            title.appendChild(createTextElement('span', 'Rare', 'rare-tag',
                'margin-left: 8px; padding: 1px 6px; border-radius: 4px; background: #8e44ad; color: #fff; font-size: 11px; font-weight: 600;'));
        }
        entry.appendChild(title);

        if (typeof item['bt.size'] === 'string' && item['bt.size']) {
            const sizeRow = createTextElement('div', undefined, 'info-detail');
            sizeRow.appendChild(createTextElement('span', 'Size:', 'info-label'));
            sizeRow.appendChild(createTextElement('span', item['bt.size'].slice(0, 20), 'info-value'));
            entry.appendChild(sizeRow);
        }

        const quantityRow = createTextElement('div', undefined, 'info-detail');
        quantityRow.appendChild(createTextElement('span', 'Quantity:', 'info-label'));
        quantityRow.appendChild(createTextElement('span', item['bt.quantity'], `info-value ${quantityClass}`));
        entry.appendChild(quantityRow);

        const price = formatPrice(item['bt.price']);
        if (price) {
            const priceRow = createTextElement('div', undefined, 'info-detail');
            priceRow.appendChild(createTextElement('span', 'Price:', 'info-label'));
            priceRow.appendChild(createTextElement('span', price, 'info-value'));
            entry.appendChild(priceRow);
        }

        const miles = distanceMiles(item);
        if (miles !== null) {
            const distanceRow = createTextElement('div', undefined, 'info-detail');
            distanceRow.appendChild(createTextElement('span', `From ${searchOrigin.zip}:`, 'info-label'));
            distanceRow.appendChild(createTextElement('span', `${miles.toFixed(1)} mi`, 'info-value'));
            entry.appendChild(distanceRow);
        }

        const productRow = createTextElement('div', undefined, 'info-detail');
        productRow.appendChild(createTextElement('span', 'Product ID:', 'info-label'));
        productRow.appendChild(createTextElement('span', item['bt.productId'], 'info-value'));
        entry.appendChild(productRow);

        const storeUrl = safeExternalUrl(item['bt.storeurl']);
        if (storeUrl) {
            const link = createTextElement('a', 'View on ABC Website', 'store-link');
            link.href = storeUrl;
            link.target = '_blank';
            link.rel = 'noopener noreferrer';
            entry.appendChild(link);
        }

        content.appendChild(entry);
    });

    infoWindow.setContent(content);
    infoWindow.open(map, marker);
}

function updateStats(inventory) {
    const totalItems = inventory.reduce((sum, item) => sum + item['bt.quantity'], 0);
    const uniqueProducts = new Set(inventory.map(item => item['bt.productId'])).size;
    const uniqueStores = new Set(inventory.map(item => `${item['bt.state']}:${item['bt.storeId']}`)).size;
    // Freshness describes the loaded data even when the current filters match nothing.
    const latestTimestamp = allInventory.reduce((latest, item) => {
        const timestamp = new Date(item['@timestamp']).getTime();
        return Number.isFinite(timestamp) ? Math.max(latest, timestamp) : latest;
    }, -Infinity);
    const lastUpdated = document.getElementById('last-updated');
    document.getElementById('total-items').textContent = totalItems.toLocaleString();
    document.getElementById('unique-products').textContent = uniqueProducts.toLocaleString();
    document.getElementById('stores-count').textContent = uniqueStores.toLocaleString();
    lastUpdated.textContent = Number.isFinite(latestTimestamp)
        ? new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' }).format(latestTimestamp)
        : 'Not available';
}

function showError(message) {
    document.getElementById('error-message').textContent = message;
    document.getElementById('error').hidden = false;
    document.getElementById('empty-results').hidden = true;
}

(function initDebugLayout() {
    const params = new URLSearchParams(window.location.search);
    if (params.get('debug') === '1') {
        document.body.classList.add('debug-layout');
    }
})();

// Load Google Maps API dynamically after config is loaded
// The deploy workflow writes the key into <meta name="google-maps-api-key">.
// Local development can instead define GOOGLE_MAPS_API_KEY in config.js.
function getMapsApiKey() {
    const meta = document.querySelector('meta[name="google-maps-api-key"]');
    const metaKey = meta ? meta.getAttribute('content') : '';
    if (metaKey) return metaKey;
    return typeof GOOGLE_MAPS_API_KEY === 'undefined' ? '' : GOOGLE_MAPS_API_KEY;
}

// Without the map, the inventory is still shown in the list view.
function useListOnly() {
    const mapButton = document.getElementById('view-map-button');
    mapButton.disabled = true;
    mapButton.title = 'The map is not available';
    setView('list', false);
    loadInventory();
}

function loadGoogleMaps() {
    const apiKey = getMapsApiKey();
    if (!apiKey || apiKey === 'YOUR_API_KEY_HERE') {
        console.warn('No Google Maps API key in config.js; showing the list view only.');
        useListOnly();
        return;
    }

    const script = document.createElement('script');
    script.src = `https://maps.googleapis.com/maps/api/js?key=${encodeURIComponent(apiKey)}&callback=initMap&loading=async`;
    script.async = true;
    script.defer = true;
    window.gm_authFailure = function() {
        console.warn('Google Maps rejected the API key; showing the list view only.');
        useListOnly();
    };
    script.onerror = function() {
        console.warn('Google Maps could not be loaded; showing the list view only.');
        useListOnly();
    };
    document.head.appendChild(script);
}

// Attach control handlers here rather than with inline onclick/onchange
// attributes, which the Content-Security-Policy blocks.
function startApp() {
    document.getElementById('region-select').addEventListener('change', filterByRegion);
    document.getElementById('listing-select').addEventListener('change', filterByListing);
    document.getElementById('rare-only').addEventListener('change', filterByDetails);
    document.getElementById('category-select').addEventListener('change', filterByDetails);
    document.getElementById('size-select').addEventListener('change', filterByDetails);
    const filterByDetailsSoon = debounce(filterByDetails, 300);
    document.getElementById('price-min').addEventListener('input', filterByDetailsSoon);
    document.getElementById('price-max').addEventListener('input', filterByDetailsSoon);
    updateListingVisibility(selectedRegion);
    document.getElementById('select-products-button').addEventListener('click', selectAllProducts);
    document.getElementById('clear-products-button').addEventListener('click', clearProductFilter);
    document.getElementById('retry-button').addEventListener('click', retryInventory);
    document.getElementById('reset-filters-button').addEventListener('click', resetFilters);
    document.getElementById('view-map-button').addEventListener('click', () => setView('map'));
    document.getElementById('view-list-button').addEventListener('click', () => setView('list'));
    document.getElementById('list-sort').addEventListener('change', sortList);
    document.getElementById('zip-input').addEventListener('input', debounce(filterByLocation, 300));
    document.getElementById('radius-select').addEventListener('change', filterByLocation);
    let savedView = 'map';
    try {
        savedView = localStorage.getItem(VIEW_STORAGE_KEY) || 'map';
    } catch (storageError) {
        console.log('Could not read saved view:', storageError.message);
    }
    setView(savedView);
    loadGoogleMaps();
}

document.addEventListener('DOMContentLoaded', startApp);
