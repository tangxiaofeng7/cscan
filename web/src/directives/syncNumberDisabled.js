// Element Plus writes aria-disabled on mount only. Keep native and announced states aligned.
function sync(form) {
  form.querySelectorAll('input[role="spinbutton"]').forEach(input => {
    const state = String(input.disabled)
    if (input.getAttribute('aria-disabled') !== state) input.setAttribute('aria-disabled', state)
  })
}

export const vSyncNumberDisabled = {
  mounted: sync,
  updated(form, { value, oldValue }) {
    if (value !== oldValue) sync(form)
  }
}
