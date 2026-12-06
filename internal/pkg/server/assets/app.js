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
    async function updateStats() {
        try {
            const resp = await fetch('/api/stats');
            const data = await resp.json();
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
    const shownPairs = new Set();

    function addDiscoveryRow(res) {
        const key = [res.record_a, res.record_b].sort().join('\n');
        if (shownPairs.has(key)) {
            return false;
        }
        shownPairs.add(key);

        const row = document.createElement('tr');
        row.innerHTML = `
            <td>${res.record_a} <span class="text-muted">↔</span> ${res.record_b}</td>
            <td><span class="similarity-badge">${(res.score * 100).toFixed(2)}%</span></td>
            <td>${res.algorithm}</td>
            <td><span class="status">Potential</span></td>
            <td><button class="btn btn-primary btn-sm" onclick="resolvePair('${res.record_a}', '${res.record_b}', this)">Resolve</button></td>
        `;

    if (res.resolved) {
        row.style.opacity = '0.5';
        row.querySelector('.status').textContent = 'Resolved';
        row.querySelector('button').disabled = true;
    }
        discoveryBody.prepend(row);
        return true;
    }

    // Results found before this page connected were broadcast to nobody, so load them from the store.
    async function loadDuplicates() {
        try {
            const resp = await fetch('/api/duplicates');
            const dups = await resp.json();
            (dups || []).forEach(addDiscoveryRow);
        } catch (err) {
            console.error('Failed to load duplicates:', err);
        }
    }

    loadDuplicates();
    updateStats();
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
                
                incrementStat(statResolved);
                let potential = parseInt(statDuplicates.textContent);
                statDuplicates.textContent = potential - 1;
            }
        } catch (err) {
            console.error('Resolution failed:', err);
        }
    };
});
