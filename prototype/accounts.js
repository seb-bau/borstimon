let account = null

async function startSession() {
  const form = get('login')
  form.onsubmit = async event => {
    event.preventDefault()
    get('signIn').disabled = true
    try {
      const session = await request('/session','POST',Object.fromEntries(new FormData(form)),'/api')
      form.reset()
      showInventory(session)
    } catch (error) {
      message(error,get('loginError'))
    } finally {
      get('signIn').disabled = false
    }
  }
  get('logout').onclick = async () => {
    try {
      await request('/session','DELETE',undefined,'/api')
      history.replaceState(null,'',location.pathname)
      location.reload()
    } catch (error) {
      message(error)
    }
  }
  get('manage').onclick = () => showAccounts()
  get('password').onclick = passwordDialog
  try {
    showInventory(await request('/session','GET',undefined,'/api'))
  } catch (error) {
    if (error.status !== 401) message(error,get('loginError'))
    get('signIn').disabled = false
    if (document.activeElement === document.body) get('username').focus()
  }
}

function showInventory(session) {
  account = session
  document.body.classList.toggle('viewer',!account.admin)
  document.body.classList.remove('signedOut')
  startDashboard()
  poll()
}

function passwordDialog() {
  dialog('Passwort ändern',`<label>Bisheriges Passwort<input name="current" type="password" autocomplete="current-password" required></label>
    <label>Neues Passwort · mindestens 12 Zeichen<input name="password" type="password" autocomplete="new-password" minlength="12" required></label>
    <label>Passwort wiederholen<input name="repeat" type="password" autocomplete="new-password" required></label>
    <p>Alle Sitzungen deines Kontos werden beendet.</p>
    <div class="actions"><button class="primary">Ändern und abmelden</button></div>`,async fields => {
    try {
      const {current,password,repeat} = Object.fromEntries(fields)
      if (password !== repeat) throw new Error('Die Passwörter stimmen nicht überein.')
      await request('/password','PUT',{current,password},'/api')
      location.reload()
    } catch (error) {
      message(error,get('formError'))
    }
  })
}

async function showAccounts() {
  try {
    const users = await request('/users','GET',undefined,'/api')
    dialog('Benutzer verwalten','<div id="users"></div><div class="actions"><button class="primary">＋ Benutzer anlegen</button></div>',() => accountDialog())
    for (const user of users) {
      const row = document.createElement('div')
      row.className = 'row'
      const name = textElement('strong',user.username)
      name.append(textElement('small',user.admin ? 'Administrator' : 'Leserechte'))
      const self = user.username === account.username
      const edit = textElement('button',self ? 'Passwort ändern' : 'Bearbeiten')
      edit.type = 'button'
      edit.onclick = self ? passwordDialog : () => accountDialog(user)
      row.append(name,edit)
      get('users').append(row)
    }
  } catch (error) {
    message(error,modal.open ? get('formError') : get('error'))
  }
}

function accountDialog(user) {
  dialog(user ? user.username + ' bearbeiten' : 'Benutzer anlegen',`
    ${user ? '' : '<label>Benutzername<input name="username" autocomplete="off" required maxlength="48" pattern="[a-zA-Z0-9][a-zA-Z0-9._\\-]*"></label><small>Mit Buchstabe oder Ziffer beginnen. Erlaubt sind a–z, 0–9, Punkt, Unterstrich und Bindestrich.</small>'}
    <label>Rolle<select name="role"><option value="viewer">Leserechte</option><option value="admin">Administrator</option></select></label>
    <label>Passwort · mindestens 12 Zeichen<input type="password" autocomplete="new-password" name="password" minlength="12" ${user ? '' : 'required'}></label>
    ${user ? '<p>Leer lassen, um das Passwort zu behalten. Speichern beendet alle Sitzungen dieses Kontos.</p>' : ''}
    <div class="actions"><button type="button" id="backUsers">Zurück</button>
    <button class="primary" value="save">Speichern</button>${user ? '<button value="delete">Löschen</button>' : ''}</div>`,async (fields,choice) => {
    const username = user?.username || fields.get('username')
    if (choice === 'delete' && !confirm(username + ' wirklich löschen?')) return
    try {
      const method = choice === 'delete' ? 'DELETE' : user ? 'PUT' : 'POST'
      await request('/users',method,{username,admin:fields.get('role') === 'admin',password:fields.get('password')},'/api')
      await showAccounts()
    } catch (error) {
      message(error,get('formError'))
    }
  })
  get('backUsers').onclick = () => showAccounts()
  if (user?.admin) modal.querySelector('[name=role]').value = 'admin'
}
