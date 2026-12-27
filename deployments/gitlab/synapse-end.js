'use strict';
async function signOut() {
  const current = () => fetch('/api/v4/user', {cache: 'no-store', redirect: 'error'});
  const session = await current();
  if (session.ok) {
    const page = await fetch('/', {redirect: 'error'});
    if (!page.ok) throw Error();
    const doc = new DOMParser().parseFromString(await page.text(), 'text/html');
    const token = doc.querySelector('meta[name="csrf-token"]')?.content;
    if (!token) throw Error();
    await fetch('/users/sign_out', {
      method: 'POST', redirect: 'manual', headers: {'X-CSRF-Token': token},
    });
    if ((await current()).status !== 401) throw Error();
  } else if (session.status !== 401) throw Error();
  location.replace('http://portal.localhost:8080/login');
}
signOut().catch(() => {
  document.querySelector('p').textContent = 'GitLab sign out incomplete. Open GitLab and select Sign out.';
});
