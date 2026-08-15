// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

(function() {
    const form = document.getElementById('work-form');
    const statusEl = document.getElementById('status');
    const submitBtn = document.getElementById('submit-btn');
    const fileInput = document.getElementById('attachments');
    const fileList = document.getElementById('file-list');
    const fileDrop = document.getElementById('file-drop');
    const timelineInput = document.getElementById('timeline_days');
    const rateInput = document.getElementById('daily_rate');
    const estimatedGroup = document.getElementById('estimated-total-group');
    const estimatedTotal = document.getElementById('estimated-total');

    let selectedFiles = [];

    // ── Live estimated total ──────────────────────────────────
    function updateTotal() {
        const days = parseInt(timelineInput.value, 10);
        const rate = parseInt(rateInput.value, 10);
        if (days > 0 && rate >= 200) {
            const total = days * rate;
            estimatedGroup.classList.remove('hidden');
            estimatedTotal.textContent =
                `Estimated total: ₹${total.toLocaleString('en-IN')} (${days} day${days !== 1 ? 's' : ''} × ₹${rate}/day)`;
        } else {
            estimatedGroup.classList.add('hidden');
        }
    }

    timelineInput.addEventListener('input', updateTotal);
    rateInput.addEventListener('input', updateTotal);

    // ── File handling ─────────────────────────────────────────
    function renderFiles() {
        fileList.replaceChildren();
        selectedFiles.forEach((file, i) => {
            const item = document.createElement('div');
            item.className = 'flex items-center gap-2 rounded-md border border-border bg-card px-3 py-1.5 text-xs text-muted-foreground';

            const name = document.createElement('span');
            name.className = 'flex-1 overflow-hidden text-ellipsis whitespace-nowrap';
            name.title = file.name;
            name.textContent = file.name;

            const size = document.createElement('span');
            size.className = 'text-muted-foreground/60';
            size.textContent = `${(file.size / 1024).toFixed(0)} KB`;

            const remove = document.createElement('button');
            remove.type = 'button';
            remove.setAttribute('aria-label', `Remove ${file.name}`);
            remove.className = 'shrink-0 text-muted-foreground transition-colors hover:text-[#f38ba8]';
            remove.innerHTML = '<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"></path><path d="m6 6 12 12"></path></svg>';
            remove.addEventListener('click', () => {
                selectedFiles.splice(i, 1);
                renderFiles();
            });

            item.appendChild(name);
            item.appendChild(size);
            item.appendChild(remove);
            fileList.appendChild(item);
        });
    }

    fileInput.addEventListener('change', () => {
        Array.from(fileInput.files).forEach((f) => {
            if (!selectedFiles.find((x) => x.name === f.name && x.size === f.size)) {
                selectedFiles.push(f);
            }
        });
        fileInput.value = '';
        renderFiles();
    });

    fileDrop.addEventListener('dragover', (e) => {
        e.preventDefault();
        fileDrop.classList.add('border-primary/60', 'bg-primary/5');
    });
    fileDrop.addEventListener('dragleave', () => {
        fileDrop.classList.remove('border-primary/60', 'bg-primary/5');
    });
    fileDrop.addEventListener('drop', (e) => {
        e.preventDefault();
        fileDrop.classList.remove('border-primary/60', 'bg-primary/5');
        Array.from(e.dataTransfer.files).forEach((f) => {
            if (!selectedFiles.find((x) => x.name === f.name && x.size === f.size)) {
                selectedFiles.push(f);
            }
        });
        renderFiles();
    });

    // ── Validation ─────────────────────────────────────────────
    function showError(id, msg) {
        const el = document.getElementById(id);
        if (el) {
            el.textContent = msg;
            el.classList.remove('hidden');
        }
    }
    function clearError(id) {
        const el = document.getElementById(id);
        if (el) el.classList.add('hidden');
    }

    function validate() {
        let ok = true;

        const name = document.getElementById('name').value.trim();
        clearError('name-error');
        if (!name) { showError('name-error', 'Name is required.'); ok = false; }

        const email = document.getElementById('email').value.trim();
        clearError('email-error');
        if (!email || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
            showError('email-error', 'A valid email is required.'); ok = false;
        }

        const service = document.getElementById('service').value;
        clearError('service-error');
        if (!service) { showError('service-error', 'Please select a service type.'); ok = false; }

        const title = document.getElementById('title').value.trim();
        clearError('title-error');
        if (!title) { showError('title-error', 'Give the project a short name.'); ok = false; }

        const desc = document.getElementById('description').value.trim();
        clearError('description-error');
        if (!desc) { showError('description-error', 'A description is required.'); ok = false; }

        const days = parseInt(timelineInput.value, 10);
        clearError('timeline-error');
        if (!days || days < 1) { showError('timeline-error', 'Please enter a number of days.'); ok = false; }

        const rate = parseInt(rateInput.value, 10);
        clearError('rate-error');
        if (!rate || rate < 200) { showError('rate-error', 'Minimum is ₹200/day.'); ok = false; }

        return ok;
    }

    // ── Submit ─────────────────────────────────────────────────
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        statusEl.className = 'hidden rounded-md border px-4 py-3 text-sm';
        statusEl.textContent = '';

        if (!validate()) return;

        const data = new FormData();
        data.append('name', document.getElementById('name').value.trim());
        data.append('email', document.getElementById('email').value.trim());
        data.append('phone', document.getElementById('phone').value.trim());
        data.append('service', document.getElementById('service').value);
        data.append('title', document.getElementById('title').value.trim());
        data.append('description', document.getElementById('description').value.trim());
        data.append('tech_pref', document.getElementById('tech_pref').value.trim());
        data.append('timeline_days', timelineInput.value);
        data.append('daily_rate', rateInput.value);
        data.append('notes', document.getElementById('notes').value.trim());

        selectedFiles.forEach((f) => data.append('attachments', f));

        submitBtn.disabled = true;
        submitBtn.textContent = 'Sending…';

        try {
            const res = await fetch('__HOSTNAME__/api/work-request', {
                method: 'POST',
                body: data,
            });

            if (res.ok) {
                statusEl.className = 'rounded-md border px-4 py-3 text-sm border-[#a6e3a1]/25 bg-[#a6e3a1]/10 text-[#a6e3a1]';
                statusEl.textContent = "Request sent — I'll be in touch within 1–2 business days.";
                form.reset();
                selectedFiles = [];
                renderFiles();
                estimatedGroup.classList.add('hidden');
                statusEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
            } else {
                const body = await res.text().catch(() => '');
                statusEl.className = 'rounded-md border px-4 py-3 text-sm border-[#f38ba8]/25 bg-[#f38ba8]/10 text-[#f38ba8]';
                statusEl.textContent = body || `Something went wrong (${res.status}). Try again or reach out directly.`;
            }
        } catch (err) {
            // Simplified from the original, which tried to read
            // `err.response.json()` here — a fetch() network-error
            // `Error` has no `.response` property (that's an
            // axios-ism), so that branch always threw and fell
            // through to this same message anyway. No behavior
            // change, just removed the dead code.
            statusEl.className = 'rounded-md border px-4 py-3 text-sm border-[#f38ba8]/25 bg-[#f38ba8]/10 text-[#f38ba8]';
            statusEl.textContent = 'Could not reach the server. Check your connection and try again.';
        } finally {
            submitBtn.disabled = false;
            submitBtn.textContent = 'Send request →';
        }
    });
})();

