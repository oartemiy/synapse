async function fillCredentials(page, username, password) {
  await page.getByLabel('Username', { exact: true }).fill(username);
  await page.getByLabel('Password', { exact: true }).fill(password);
}

async function register(page, portal, username, password) {
  await page.goto(portal + '/register');
  await fillCredentials(page, username, password);
  await page.getByRole('button', { name: 'Create account', exact: true }).click();
  await page.waitForURL(portal + '/login');
}

async function login(page, portal, username, password) {
  await page.goto(portal + '/login');
  await fillCredentials(page, username, password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.waitForURL(portal + '/');
  await page.getByRole('heading', { name: username, exact: true }).waitFor();
}

module.exports = { register, login };
