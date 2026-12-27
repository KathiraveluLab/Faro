document.addEventListener('DOMContentLoaded', () => {
    const discoveryBody = document.getElementById('discovery-body');
    const statScanned = document.getElementById('stat-scanned');
    const statDuplicates = document.getElementById('stat-duplicates');
    const statResolved = document.getElementById('stat-resolved');

    // 1. WebSocket Setup
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${protocol}//${window.location.host}/ws`);

    ws.onmessage = (event) => {
        const result = JSON.parse(event.data);
        if (addDiscoveryRow(result)) {
            incrementStat(statDuplicates);
        }
    };

    ws.onclose = () => {
        console.log('WebSocket connection closed. Attempting reconnect...');
        setTimeout(() => window.location.reload(), 5000);
    };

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

    window.resolvePair = async (a, b, btn) => {
        try {
            const resp = await fetch('/api/resolve', {
                method: 'POST',
                headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({record_a: a, record_b: b})
            });

            if (resp.ok) {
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
            }
        } catch (err) {
            console.error('Resolution failed:', err);
        }
    };
});
