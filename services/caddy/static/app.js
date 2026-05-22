/* Dashboard — HTMX + Chart.js */

let eventVolumeChart = null;
let lcpTrendChart = null;

function getSiteId() {
    return document.getElementById('site-selector').value;
}

function setFetcherUrls(siteId) {
    document.getElementById('aggregates-fetcher')
        .setAttribute('hx-get', `/aggregates?site_id=${siteId}`);
    document.getElementById('experiments-fetcher')
        .setAttribute('hx-get', `/config/${siteId}`);
}

/* Update fetcher URLs and trigger refresh on site change */
document.getElementById('site-selector').addEventListener('change', () => {
    const siteId = getSiteId();
    setFetcherUrls(siteId);
    htmx.trigger('#aggregates-fetcher', 'fetch');
    htmx.trigger('#experiments-fetcher', 'fetch');
});

function renderCharts(event) {
    const xhr = event.detail.xhr;
    if (xhr.status !== 200) {
        console.error('Failed to load aggregates:', xhr.statusText);
        return;
    }

    let data;
    try {
        data = JSON.parse(xhr.responseText);
    } catch (e) {
        console.error('Invalid JSON from aggregates:', e);
        return;
    }

    const rows = data.aggregates || [];

    const labels = rows.map(r => {
        try {
            const url = new URL(r.page_url);
            return url.pathname || r.page_url;
        } catch {
            return r.page_url;
        }
    });
    const eventCounts = rows.map(r => r.event_count);
    const p75Values = rows.map(r => r.p75_lcp_ms ?? 0);

    const windowLabel = rows.length > 0 && rows[0].window_start
        ? `Window: ${rows[0].window_start} – ${rows[0].last_seen}`
        : '';

    /* Event Volume Bar Chart */
    const volCtx = document.getElementById('eventVolumeChart').getContext('2d');
    if (eventVolumeChart) {
        eventVolumeChart.destroy();
    }
    eventVolumeChart = new Chart(volCtx, {
        type: 'bar',
        data: {
            labels: labels,
            datasets: [{
                label: 'Event Count',
                data: eventCounts,
                backgroundColor: 'rgba(54, 162, 235, 0.6)',
                borderColor: 'rgba(54, 162, 235, 1)',
                borderWidth: 1,
                borderRadius: 4,
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            plugins: {
                legend: { display: false },
                title: windowLabel ? { display: true, text: windowLabel, font: { size: 11 } } : { display: false },
                tooltip: {
                    callbacks: {
                        afterLabel: (ctx) => {
                            const row = rows[ctx.dataIndex];
                            return row.page_url;
                        }
                    }
                }
            },
            scales: {
                y: {
                    beginAtZero: true,
                    title: { display: true, text: 'Events' }
                },
                x: {
                    title: { display: true, text: 'Page' }
                }
            }
        }
    });

    /* p75 LCP Line Chart (per-page points) */
    const lcpCtx = document.getElementById('lcpTrendChart').getContext('2d');
    if (lcpTrendChart) {
        lcpTrendChart.destroy();
    }
    lcpTrendChart = new Chart(lcpCtx, {
        type: 'line',
        data: {
            labels: labels,
            datasets: [{
                label: 'p75 LCP (ms)',
                data: p75Values,
                borderColor: 'rgba(255, 99, 132, 1)',
                backgroundColor: 'rgba(255, 99, 132, 0.2)',
                borderWidth: 2,
                pointRadius: 4,
                pointBackgroundColor: 'rgba(255, 99, 132, 1)',
                tension: 0.3,
                fill: true,
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            plugins: {
                legend: { display: false },
                title: windowLabel ? { display: true, text: windowLabel, font: { size: 11 } } : { display: false },
                tooltip: {
                    callbacks: {
                        afterLabel: (ctx) => {
                            const row = rows[ctx.dataIndex];
                            return row.page_url;
                        }
                    }
                }
            },
            scales: {
                y: {
                    beginAtZero: true,
                    title: { display: true, text: 'LCP (ms)' }
                },
                x: {
                    title: { display: true, text: 'Page' }
                }
            }
        }
    });
}

function renderExperiments(event) {
    const xhr = event.detail.xhr;
    const list = document.getElementById('experiments-list');
    const meta = document.getElementById('experiments-meta');

    if (xhr.status !== 200) {
        list.innerHTML = '<li class="empty">Unable to load experiments.</li>';
        meta.textContent = '';
        return;
    }

    let data;
    try {
        data = JSON.parse(xhr.responseText);
    } catch (e) {
        list.innerHTML = '<li class="empty">Invalid experiments data.</li>';
        meta.textContent = '';
        return;
    }

    const experiments = data.active_experiments || [];
    if (experiments.length === 0) {
        list.innerHTML = '<li class="empty">No active experiments.</li>';
    } else {
        list.innerHTML = experiments.map(exp =>
            `<li>
                <span class="exp-name">${escapeHtml(exp.name)}</span>
                <span class="exp-variant ${escapeHtml(exp.variant)}">${escapeHtml(exp.variant)}</span>
            </li>`
        ).join('');
    }

    meta.textContent = `Sampling rate: ${(data.sampling_rate * 100).toFixed(0)}%`;
}

function escapeHtml(str) {
    if (str == null) return '';
    const div = document.createElement('div');
    div.textContent = String(str);
    return div.innerHTML;
}
