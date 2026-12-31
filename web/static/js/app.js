// ── Alpine.js Stores & Utilities ──

// Dark mode store with localStorage persistence
document.addEventListener('alpine:init', () => {
    // Read server-side theme preference from meta tag
    const serverTheme = document.querySelector('meta[name="theme"]')?.content;

    Alpine.store('darkMode', {
        on: localStorage.getItem('darkMode') !== null
            ? localStorage.getItem('darkMode') === 'true'
            : (serverTheme === 'dark' || window.matchMedia('(prefers-color-scheme: dark)').matches),

        toggle() {
            this.on = !this.on;
            localStorage.setItem('darkMode', this.on);
            this.apply();
        },

        apply() {
            if (this.on) {
                document.documentElement.classList.add('dark');
            } else {
                document.documentElement.classList.remove('dark');
            }
        },

        init() {
            // Apply dark mode immediately on init
            this.apply();
        }
    });
});

// Today's date in the browser's timezone as YYYY-MM-DD, sent with calendar requests
function localDate() {
    const now = new Date();
    const pad = (n) => String(n).padStart(2, '0');
    return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

// Clock component: current time, date, and a time-of-day greeting
function clock() {
    return {
        time: '',
        date: '',
        greeting: '',
        init() {
            this.updateTime();
            setInterval(() => this.updateTime(), 1000);
        },
        updateTime() {
            const now = new Date();
            this.time = now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
            this.date = now.toLocaleDateString([], { weekday: 'long', month: 'long', day: 'numeric' });
            const h = now.getHours();
            this.greeting = h < 5 ? 'Good night' : h < 12 ? 'Good morning' : h < 18 ? 'Good afternoon' : 'Good evening';
        }
    };
}

// Reload-config button: asks the server to re-read homepage.yaml, then
// refreshes the page so every section (title, grid, bookmarks) shows the new
// config. If the config is invalid, the button turns red and its tooltip
// shows the error; the server keeps using the last valid config.
function reloadButton() {
    return {
        busy: false,
        error: '',
        async reload() {
            this.busy = true;
            this.error = '';
            try {
                const response = await fetch('/api/reload', { method: 'POST' });
                const data = await response.json().catch(() => ({}));
                if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
                window.location.reload();
            } catch (err) {
                this.error = err.message;
                this.busy = false;
                console.warn('[homeland] config reload failed:', err);
            }
        }
    };
}

// ── Keyboard Shortcuts ──
document.addEventListener('keydown', (e) => {
    // "/" focuses the search bar when it is shown.
    if (e.key === '/' && !isInputFocused()) {
        const searchInput = document.getElementById('search-input');
        if (!searchInput) return;
        e.preventDefault();
        searchInput.focus();
        searchInput.select();
    }
});

function isInputFocused() {
    const tag = document.activeElement?.tagName?.toLowerCase();
    return tag === 'input' || tag === 'textarea' || tag === 'select';
}

// ── HTMX Event Hooks ──

// Suppress swaps on error responses — prevents error HTML from replacing working content
document.addEventListener('htmx:beforeSwap', (e) => {
    const status = e.detail.xhr.status;
    // If the server returned an error, keep existing content instead of swapping in error HTML
    if (status >= 400 || status === 0) {
        e.detail.shouldSwap = false;
        e.detail.isError = false; // prevent HTMX from showing error state
        console.warn(`[homeland] HTMX request to ${e.detail.pathInfo?.requestPath || 'unknown'} failed (${status}), keeping current content`);
    }
});

// Log response errors silently without disrupting the UI
document.addEventListener('htmx:responseError', (e) => {
    console.warn('[homeland] HTMX response error:', e.detail);
});

// Handle connection errors (server unreachable) — prevent swap
document.addEventListener('htmx:sendError', (e) => {
    console.warn('[homeland] HTMX send error — server may be unreachable');
});

// ── Search: arrow keys move the selection, Enter opens it ──
(() => {
    const input = document.getElementById('search-input');
    const results = document.getElementById('search-results');
    if (!input || !results) return;

    // Set when Enter is pressed before the results for the typed text arrive.
    let openWhenReady = false;

    const options = () => [...results.querySelectorAll('[role="option"]')];
    const selected = () => results.querySelector('[aria-selected="true"]');
    // True once the server has answered for exactly what is in the box now.
    const isCurrent = () => results.querySelector('[data-query]')?.dataset.query === input.value;

    function select(option) {
        selected()?.setAttribute('aria-selected', 'false');
        input.setAttribute('aria-expanded', String(options().length > 0));
        if (!option) {
            input.removeAttribute('aria-activedescendant');
            return;
        }
        option.setAttribute('aria-selected', 'true');
        option.scrollIntoView({ block: 'nearest' });
        input.setAttribute('aria-activedescendant', option.id);
    }

    function close() {
        openWhenReady = false;
        results.innerHTML = '';
        select(null);
    }

    input.addEventListener('input', () => { openWhenReady = false; });

    input.addEventListener('keydown', (e) => {
        if (e.isComposing) return; // Enter and arrows belong to the input method

        if (e.key === 'Escape') {
            input.value = '';
            input.dispatchEvent(new Event('input', { bubbles: true })); // drop any pending search
            input.blur();
            close();
        } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const list = options();
            if (list.length === 0) {
                if (input.value.trim() && !isCurrent()) htmx.trigger(input, 'refresh-search');
                return;
            }
            const step = e.key === 'ArrowDown' ? 1 : -1;
            const next = (list.indexOf(selected()) + step + list.length) % list.length;
            select(list[next]);
        } else if (e.key === 'Enter' && input.value.trim()) {
            e.preventDefault();
            if (isCurrent()) {
                selected()?.click();
            } else {
                openWhenReady = true;
                htmx.trigger(input, 'refresh-search');
            }
        }
    });

    results.addEventListener('htmx:afterSwap', () => {
        if (!input.value.trim()) return close();
        select(options()[0]);
        if (openWhenReady && isCurrent()) {
            openWhenReady = false;
            selected()?.click();
        }
    });

    // Close search results when clicking outside
    document.addEventListener('click', (e) => {
        if (!results.contains(e.target) && !input.contains(e.target)) close();
    });
})();
