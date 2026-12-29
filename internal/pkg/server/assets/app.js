document.addEventListener('DOMContentLoaded', () => {
    const discoveryBody = document.getElementById('discovery-body');
    const statScanned = document.getElementById('stat-scanned');
    const statDuplicates = document.getElementById('stat-duplicates');
    const statUnknown = document.getElementById('stat-unknown');
    const statResolved = document.getElementById('stat-resolved');

    // 1. WebSocket Setup
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const streamIndicator = document.getElementById('stream-indicator');
    const streamStatus = document.getElementById('stream-status');
    const firstRetryDelay = 1000;
    const maxRetryDelay = 10000;
    let retryDelay = firstRetryDelay;
    let missedResults = false; // the connection was down, so the table can be out of date

    function connect() {
        const ws = new WebSocket(`${protocol}//${window.location.host}/ws`);

        ws.onopen = async () => {
            if (missedResults) {
                try {
                    await syncWithServer();
                } catch (err) {
                    console.error('Failed to sync after reconnecting:', err);
                    ws.close(); // onclose tries again
                    return;
                }
            }
            if (ws.readyState !== WebSocket.OPEN) {
                return; // closed again while syncing
            }
            missedResults = false;
            retryDelay = firstRetryDelay;
            streamIndicator.classList.remove('offline');
            streamStatus.textContent = 'Real-time Stream Active';
        };

        ws.onmessage = (event) => {
            const result = JSON.parse(event.data);
            activeSyncs.forEach(arrived => arrived.push(result));
            if (addDiscoveryRow(result)) {
                incrementStat(statDuplicates);
            }
        };

        // Also runs when a connection attempt fails.
        ws.onclose = () => {
            missedResults = true;
            streamIndicator.classList.add('offline');
            streamStatus.textContent = 'Connection lost. Reconnecting…';
            setTimeout(connect, retryDelay);
            retryDelay = Math.min(retryDelay * 2, maxRetryDelay);
        };
    }

    // Each running sync collects the results that arrive while it loads, as its response can be older.
    const activeSyncs = new Set();

    // Rebuild the table from the store. A restarted server may not know the pairs shown before.
    async function syncWithServer() {
        const arrived = [];
        activeSyncs.add(arrived);
        try {
            const resp = await fetch('/api/duplicates');
            if (!resp.ok) {
                throw new Error(`/api/duplicates returned ${resp.status}`);
            }
            const stored = await resp.json();
            discoveryBody.replaceChildren();
            shownPairs.clear();
            stored.forEach(addDiscoveryRow);
            arrived.forEach(addDiscoveryRow);
        } finally {
            activeSyncs.delete(arrived);
        }
        updateStats();
    }

    // 2. Statistics Polling
    let clicks = 0; // pairs resolved on this page

    async function updateStats() {
        const before = clicks;
        try {
            const resp = await fetch('/api/stats');
            const data = await resp.json();
            if (before !== clicks) {
                return updateStats(); // these counts can be older than the click
            }
            statScanned.textContent = data.total_records;
            statDuplicates.textContent = data.duplicates;
            statUnknown.textContent = data.patient_unknown;
            statResolved.textContent = data.resolved;
        } catch (err) {
            console.error('Failed to fetch stats:', err);
        }
    }

    function incrementStat(element) {
        let val = parseInt(element.textContent);
        element.textContent = val + 1;
    }

    // A pair can arrive from both /api/duplicates and the WebSocket, in either ID order.
    const shownPairs = new Map(); // pair -> its row

    function markResolved(row) {
        row.style.opacity = '0.5';
        row.querySelector('.status').textContent = 'Resolved';
        row.querySelector('button').disabled = true;
    }

    function addDiscoveryRow(res) {
        if (res.patient_unknown) {
            return false;
        }
        const key = [res.record_a, res.record_b].sort().join('\n');
        const shown = shownPairs.get(key);
        if (shown) {
            // A worker's result never says resolved, so the stored copy can come second.
            if (res.resolved) {
                markResolved(shown);
            }
            return false;
        }

        const row = document.createElement('tr');
        shownPairs.set(key, row);
        row.innerHTML = `
            <td><span class="text-muted">↔</span></td>
            <td><span class="similarity-badge"></span></td>
            <td></td>
            <td><span class="status">Potential</span></td>
            <td><button class="btn btn-primary btn-sm">Resolve</button></td>
        `;
        row.cells[0].prepend(`${res.record_a} `);
        row.cells[0].append(` ${res.record_b}`);
        row.querySelector('.similarity-badge').textContent = `${(res.score * 100).toFixed(2)}%`;
        row.cells[2].textContent = res.algorithm;
        const btn = row.querySelector('button');
        btn.addEventListener('click', () => resolvePair(res.record_a, res.record_b, btn));

        if (res.resolved) {
            markResolved(row);
        }
        discoveryBody.prepend(row);
        return true;
    }

    // Results found before this page connected were broadcast to nobody, so load them from the store.
    async function loadDuplicates() {
        try {
            const resp = await fetch('/api/duplicates');
            const dups = await resp.json();
            const alreadyShown = (dups || []).filter(dup => !addDiscoveryRow(dup));
            if (alreadyShown.length > 0) {
                updateStats(); // the WebSocket counted these stored pairs as new
            }
        } catch (err) {
            console.error('Failed to load duplicates:', err);
        }
    }

    updateStats();
    loadDuplicates();
    setInterval(updateStats, 10000); // Poll every 10 seconds
    connect();

    function showResolveError(btn, message) {
        const error = document.createElement('div');
        error.className = 'resolve-error';
        error.setAttribute('role', 'alert');
        error.textContent = `Not resolved: ${message}`;
        btn.after(error);
        btn.textContent = 'Resolve';
        btn.disabled = false;
    }

    window.resolvePair = async (a, b, btn) => {
        btn.parentElement.querySelector('.resolve-error')?.remove();
        btn.disabled = true;
        btn.textContent = 'Resolving…';
        try {
            const resp = await fetch('/api/resolve', {
                method: 'POST',
                headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({record_a: a, record_b: b})
            });

            if (resp.ok) {
                if (!btn.isConnected) {
                    await syncWithServer(); // the table was rebuilt while this was saved
                    return;
                }
                // Update UI immediately
                const row = btn.closest('tr');
                row.style.transition = 'all 0.5s ease';
                row.style.opacity = '0.3';
                row.style.background = '#f0fff0';
                btn.disabled = true;
                btn.textContent = 'Resolved';
                row.querySelector('.status').textContent = 'Resolved';
                
                clicks++;
                incrementStat(statResolved);
                let potential = parseInt(statDuplicates.textContent);
                statDuplicates.textContent = potential - 1;
            } else {
                // The server explains its errors in plain text. A proxy may answer with an HTML page.
                const isText = (resp.headers.get('Content-Type') || '').startsWith('text/plain');
                const reason = isText ? (await resp.text()).trim() : '';
                showResolveError(btn, reason || `the server returned an error (${resp.status})`);
            }
        } catch (err) {
            console.error('Resolution failed:', err);
            showResolveError(btn, 'could not reach the server. Try again.');
        }
    };
});
