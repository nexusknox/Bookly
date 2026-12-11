// Ask for confirmation before submitting forms marked with data-confirm,
// e.g. <form data-confirm="Delete this service?">.
document.addEventListener("submit", (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    const message = form.dataset.confirm;
    if (message && !window.confirm(message)) {
        event.preventDefault();
    }
});

// Prevent double submission of forms: disable the submit button once a
// form is submitted.
document.addEventListener("submit", (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement) || event.defaultPrevented) return;
    form.querySelectorAll('button[type="submit"]').forEach((btn) => {
        btn.disabled = true;
    });
});
