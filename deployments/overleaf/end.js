async function end() {
  const status = () => fetch('/auth/synapse/status', { cache: 'no-store', redirect: 'error' })
  const before = await status()
  if (before.ok) {
    const { csrf } = await before.json()
    const result = await fetch('/logout', {
      method: 'POST',
      redirect: 'error',
      headers: { Accept: 'application/json', 'X-CSRF-Token': csrf },
    })
    if (!result.ok) throw Error()
  } else if (before.status !== 401) throw Error()
  if ((await status()).status !== 401) throw Error()
  location.replace(document.querySelector('main').dataset.return)
}
end().catch(() => {
  document.querySelector('main').textContent = 'Overleaf sign out incomplete. Check all sessions.'
})
