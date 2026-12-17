import { Editor } from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import Image from '@tiptap/extension-image';
import Link from '@tiptap/extension-link';

const root = document.querySelector('#admin-app');
let accessToken = null;
let refreshInProgress = null;
let editor = null;
let editorCleanup = null;
let editorNavigationGuard = null;
let routeVersion = 0;
let nextNotice = '';
let lastHistoryURL = window.location.pathname + window.location.search + window.location.hash;

class UnauthorizedError extends Error {}

function destroyEditor() {
	if (editorCleanup) editorCleanup();
	editorCleanup = null;
	if (editor) editor.destroy();
	editor = null;
}

function showLogin(message = '') {
	destroyEditor();
	root.innerHTML = `
		<section class="admin-section">
			<h1>Administración</h1>
			<p id="login-error" class="error" role="alert"></p>
			<form id="login-form">
				<label for="admin-password">Contraseña</label>
				<input id="admin-password" name="password" type="password" autocomplete="current-password" required>
				<button type="submit">Entrar</button>
			</form>
		</section>`;
	root.querySelector('#login-error').textContent = message;
	root.querySelector('#login-form').addEventListener('submit', async (event) => {
		event.preventDefault();
		const form = event.currentTarget;
		const button = form.querySelector('button');
		const error = root.querySelector('#login-error');
		button.disabled = true;
		error.textContent = 'Comprobando…';
		try {
			const response = await fetch('/api/auth/token', {
				method: 'POST',
				credentials: 'same-origin',
				cache: 'no-store',
				headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
				body: JSON.stringify({ password: new FormData(form).get('password') }),
			});
			if (!response.ok) throw new Error(response.status === 401 ? 'Contraseña incorrecta.' : 'No se pudo iniciar sesión.');
			const result = await response.json();
			accessToken = result.access_token;
			await renderRoute();
		} catch (error) {
			error.textContent = error.message || 'No se pudo iniciar sesión.';
			button.disabled = false;
			form.querySelector('input').focus();
		}
	});
	root.querySelector('#admin-password').focus();
}

async function request(path, options = {}) {
	const send = () => {
		const headers = new Headers(options.headers || {});
		headers.set('Accept', 'application/json');
		if (accessToken) headers.set('Authorization', `Bearer ${accessToken}`);
		return fetch(path, { ...options, headers, credentials: 'omit', cache: 'no-store' });
	};
	let response = await send();
	if (response.status === 401) {
		if (await refreshAccessToken()) response = await send();
		if (response.status === 401) {
			accessToken = null;
			throw new UnauthorizedError('La sesión ha caducado. Vuelve a entrar.');
		}
	}
	if (!response.ok) {
		const contentType = response.headers.get('Content-Type') || '';
		let message = 'No se pudo completar la operación.';
		if (contentType.includes('application/json')) {
			const result = await response.json();
			message = result.error || message;
		} else {
			message = (await response.text()) || message;
		}
		throw new Error(message);
	}
	if (response.status === 204) return null;
	return response.json();
}

function refreshAccessToken() {
	if (!refreshInProgress) {
		refreshInProgress = (async () => {
			try {
				const response = await fetch('/api/auth/refresh', {
					method: 'POST',
					credentials: 'same-origin',
					cache: 'no-store',
					headers: { Accept: 'application/json' },
				});
				if (!response.ok) return false;
				const result = await response.json();
				accessToken = result.access_token;
				return true;
			} catch {
				return false;
			}
		})().finally(() => { refreshInProgress = null; });
	}
	return refreshInProgress;
}

function currentRoute() {
	const path = window.location.pathname;
	if (path === '/admin' || path === '/admin/' || path === '/admin/login') return { type: 'dashboard' };
	if (path === '/admin/posts/new') return { type: 'new-post' };
	const postMatch = path.match(/^\/admin\/posts\/(\d{4}-\d{2}-\d{2}-[a-z0-9-]+\.html)$/);
	if (postMatch) return { type: 'edit-post', filename: postMatch[1] };
	const draftMatch = path.match(/^\/admin\/drafts\/([A-Za-z0-9_-]{20,64})$/);
	if (draftMatch) return { type: 'draft', id: draftMatch[1] };
	return { type: 'unknown' };
}

function navigate(path, replace = false) {
	if (replace) history.replaceState({}, '', path);
	else history.pushState({}, '', path);
	lastHistoryURL = window.location.pathname + window.location.search + window.location.hash;
	renderRoute();
}

document.addEventListener('click', (event) => {
	const link = event.target.closest('a');
	if (!link || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
	if (!link.pathname.startsWith('/admin')) return;
	event.preventDefault();
	const destination = link.pathname + link.search + link.hash;
	Promise.resolve(editorNavigationGuard ? editorNavigationGuard() : true).then((canLeave) => {
		if (canLeave) navigate(destination);
	});
});

window.addEventListener('popstate', async () => {
	if (editorNavigationGuard && !(await editorNavigationGuard())) {
		history.pushState({}, '', lastHistoryURL);
		return;
	}
	lastHistoryURL = window.location.pathname + window.location.search + window.location.hash;
	renderRoute();
});

async function renderRoute() {
	const version = ++routeVersion;
	destroyEditor();
	if (!accessToken) {
		const refreshed = await refreshAccessToken();
		if (version !== routeVersion) return;
		if (!refreshed) {
			showLogin();
			return;
		}
	}
	const route = currentRoute();
	try {
		if (route.type === 'dashboard') await renderDashboard(version);
		else if (route.type === 'new-post') {
			const draft = await request('/api/admin/drafts', {
				method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}',
			});
			if (version === routeVersion) navigate(`/admin/drafts/${draft.id}`, true);
		} else if (route.type === 'edit-post') {
			const draft = await request('/api/admin/drafts', {
				method: 'POST', headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ post_filename: route.filename }),
			});
			if (version === routeVersion) navigate(`/admin/drafts/${draft.id}`, true);
		} else if (route.type === 'draft') await renderEditor(version, route.id);
		else navigate('/admin', true);
	} catch (error) {
		if (version !== routeVersion) return;
		if (error instanceof UnauthorizedError) showLogin(error.message);
		else showFailure(error.message || 'No se pudo cargar la administración.');
	}
}

function showFailure(message) {
	destroyEditor();
	root.innerHTML = `
		<section class="admin-section">
			<h1>Administración</h1>
			<p id="admin-error" class="error" role="alert"></p>
			<button id="retry-button" type="button">Reintentar</button>
		</section>`;
	root.querySelector('#admin-error').textContent = message;
	root.querySelector('#retry-button').addEventListener('click', () => renderRoute());
}

async function renderDashboard(version) {
	root.innerHTML = `
		<div class="actions admin-heading">
			<h1>Administración</h1>
			<div class="actions">
				<a class="button" data-admin-route href="/admin/posts/new">Nuevo artículo</a>
				<button id="logout-button" class="secondary" type="button">Salir</button>
			</div>
		</div>
		<p id="admin-notice" class="notice" role="status"></p>
		<p id="admin-error" class="error" role="alert"></p>
		<section class="admin-section">
			<h2>Publicados</h2>
			<div id="post-list"></div>
		</section>
		<section class="admin-section">
			<h2>Borradores</h2>
			<div id="draft-list"></div>
		</section>
		<section class="login-section">
			<h2>Comentarios recientes</h2>
			<p id="comments-error" class="muted"></p>
			<div id="comment-list"></div>
		</section>`;
	const notice = root.querySelector('#admin-notice');
	notice.textContent = nextNotice;
	notice.hidden = !nextNotice;
	nextNotice = '';
	root.querySelector('#logout-button').addEventListener('click', () => {
		accessToken = null;
		fetch('/api/auth/logout', { method: 'POST', credentials: 'same-origin', cache: 'no-store' })
			.catch(() => {})
			.finally(() => navigate('/admin', true));
	});
	const data = await request('/api/admin');
	if (version !== routeVersion) return;
	const postList = root.querySelector('#post-list');
	if (!data.posts.length) {
		postList.innerHTML = '<p class="empty">Todavía no hay artículos publicados.</p>';
	} else {
		for (const post of data.posts) {
			const item = document.createElement('article');
			item.className = 'comment';
			const title = document.createElement('strong');
			title.textContent = post.title;
			const date = document.createElement('span');
			date.className = 'meta';
			date.textContent = post.date_label;
			const actions = document.createElement('div');
			actions.className = 'actions';
			const view = document.createElement('a');
			view.href = post.url;
			view.textContent = 'Ver';
			const edit = document.createElement('a');
			edit.href = `/admin/posts/${encodeURIComponent(post.filename)}`;
			edit.dataset.adminRoute = '';
			edit.textContent = 'Editar';
			actions.append(view, edit);
			item.append(title, document.createTextNode(' '), date, actions);
			postList.append(item);
		}
	}
	const draftList = root.querySelector('#draft-list');
	if (!data.drafts.length) {
		draftList.innerHTML = '<p class="empty">No hay borradores.</p>';
	} else {
		for (const draft of data.drafts) {
			const item = document.createElement('article');
			item.className = 'comment draft-item';
			const title = document.createElement('strong');
			title.textContent = draft.title || 'Sin título';
			const state = document.createElement('span');
			state.className = 'meta';
			state.textContent = draft.post_filename ? ' · Cambios sin publicar' : ' · Sin publicar';
			const updated = document.createElement('time');
			updated.className = 'meta';
			updated.dateTime = draft.updated_at;
			updated.textContent = `Guardado ${new Date(draft.updated_at).toLocaleString()}`;
			const actions = document.createElement('div');
			actions.className = 'actions';
			const edit = document.createElement('a');
			edit.href = `/admin/drafts/${encodeURIComponent(draft.id)}`;
			edit.textContent = 'Continuar editando';
			const discard = document.createElement('button');
			discard.type = 'button';
			discard.className = 'secondary';
			discard.textContent = 'Eliminar borrador';
			discard.addEventListener('click', async () => {
				if (!window.confirm('¿Eliminar este borrador? La versión publicada, si existe, seguirá intacta.')) return;
				discard.disabled = true;
				try {
					await request(`/api/admin/drafts/${encodeURIComponent(draft.id)}`, { method: 'DELETE' });
					nextNotice = 'Borrador eliminado.';
					await renderRoute();
				} catch (error) {
					if (error instanceof UnauthorizedError) showLogin(error.message);
					else {
						root.querySelector('#admin-error').textContent = error.message;
						discard.disabled = false;
					}
				}
			});
			actions.append(edit, discard);
			item.append(title, state, document.createElement('br'), updated, actions);
			draftList.append(item);
		}
	}
	root.querySelector('#comments-error').textContent = data.comments_error || '';
	const commentList = root.querySelector('#comment-list');
	if (!data.comments.length && !data.comments_error) {
		commentList.innerHTML = '<p class="muted">No hay comentarios.</p>';
	}
	for (const comment of data.comments) {
		const item = document.createElement('article');
		item.className = 'comment';
		const author = document.createElement('strong');
		author.textContent = comment.author;
		const postLink = document.createElement('a');
		postLink.href = `/entradas/${encodeURIComponent(comment.post_filename)}#comentarios`;
		postLink.textContent = comment.post_title;
		const date = document.createElement('time');
		date.className = 'meta';
		date.dateTime = comment.created_at;
		date.textContent = new Date(comment.created_at).toLocaleString();
		const body = document.createElement('p');
		body.textContent = comment.body;
		const remove = document.createElement('button');
		remove.type = 'button';
		remove.className = 'secondary';
		remove.textContent = 'Eliminar';
		remove.addEventListener('click', async () => {
			remove.disabled = true;
			try {
				await request(`/api/admin/comments/${comment.id}`, { method: 'DELETE' });
				nextNotice = 'Comentario eliminado.';
				await renderRoute();
			} catch (error) {
				if (error instanceof UnauthorizedError) showLogin(error.message);
				else {
					root.querySelector('#admin-error').textContent = error.message;
					remove.disabled = false;
				}
			}
		});
		item.append(author, document.createTextNode(' en '), postLink, date, body, remove);
		commentList.append(item);
	}
}

async function renderEditor(version, draftID) {
	const initial = await request(`/api/admin/drafts/${encodeURIComponent(draftID)}`);
	if (version !== routeVersion) return;
	const editing = Boolean(initial.post_filename);
	root.innerHTML = `
		<div class="editor-header">
			<p><a data-admin-route href="/admin">← Administración</a></p>
			<div class="editor-heading">
				<div>
					<h1>${editing ? 'Editar artículo' : 'Nuevo artículo'}</h1>
					<p class="muted">${editing ? 'Estás trabajando en una versión privada. La publicada no cambiará hasta que apliques los cambios.' : 'El artículo no aparecerá en el blog hasta que lo publiques.'}</p>
				</div>
				<span id="draft-status" class="save-status" role="status">Borrador guardado</span>
			</div>
		</div>
		<p id="editor-error" class="error" role="alert"></p>
		<form id="post-form">
			<div class="field">
				<label for="post-title">Título</label>
				<input id="post-title" name="title" maxlength="150" placeholder="Escribe el título" autocomplete="off">
			</div>
			<div class="field">
				<label for="post-date">Fecha de publicación</label>
				<input id="post-date" name="date" type="date" ${editing ? 'disabled' : ''}>
				${editing ? '<p class="muted">La fecha y el enlace del artículo publicado se conservan.</p>' : ''}
			</div>
			<label class="field-label" id="editor-label" for="post-content">Contenido</label>
			<div class="toolbar" role="toolbar" aria-label="Herramientas de formato">
				<button type="button" data-action="undo" aria-label="Deshacer" title="Deshacer (Ctrl o ⌘ + Z)">↶</button>
				<button type="button" data-action="redo" aria-label="Rehacer" title="Rehacer (Ctrl o ⌘ + Mayús + Z)">↷</button>
				<span class="toolbar-divider" aria-hidden="true"></span>
				<button type="button" data-action="bold" aria-label="Negrita" title="Negrita (Ctrl o ⌘ + B)"><b>B</b></button>
				<button type="button" data-action="italic" aria-label="Cursiva" title="Cursiva (Ctrl o ⌘ + I)"><i>I</i></button>
				<button type="button" data-action="strike" aria-label="Tachado"><s>S</s></button>
				<button type="button" data-action="h2">H2</button>
				<button type="button" data-action="h3">H3</button>
				<button type="button" data-action="bullet">Lista</button>
				<button type="button" data-action="ordered">1. Lista</button>
				<button type="button" data-action="quote">Cita</button>
				<button type="button" data-action="link">Enlace</button>
				<button type="button" id="image-button" class="secondary">Insertar imagen</button>
				<input id="image-file" type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden>
			</div>
			<div id="editor" class="editor"></div>
			<p class="muted" id="editor-help">El borrador se guarda automáticamente. Puedes cargar imágenes JPG, PNG, GIF o WebP de hasta 5 MB.</p>
			<div class="editor-actions">
				<div class="actions">
					<button id="save-button" type="button" class="secondary">Guardar borrador</button>
					<button id="preview-button" type="button" class="secondary">Vista previa</button>
				</div>
				<div class="actions">
					<button id="discard-button" type="button" class="secondary">Eliminar borrador</button>
					<button id="publish-button" type="submit">${editing ? 'Publicar cambios' : 'Publicar'}</button>
				</div>
			</div>
		</form>
		<dialog id="post-preview" class="preview-dialog">
			<div class="preview-toolbar">
				<strong>Vista previa</strong>
				<button id="close-preview" class="secondary" type="button">Volver al editor</button>
			</div>
			<article class="post-article preview-article">
				<h1 id="preview-title"></h1>
				<time id="preview-date" class="meta"></time>
				<div id="preview-content" class="content"></div>
			</article>
		</dialog>`;
	const titleInput = root.querySelector('#post-title');
	const dateInput = root.querySelector('#post-date');
	const status = root.querySelector('#draft-status');
	const errorBox = root.querySelector('#editor-error');
	const saveButton = root.querySelector('#save-button');
	const publishButton = root.querySelector('#publish-button');
	const discardButton = root.querySelector('#discard-button');
	const previewButton = root.querySelector('#preview-button');
	const preview = root.querySelector('#post-preview');
	titleInput.value = initial.title;
	dateInput.value = initial.date;
	editor = new Editor({
		element: root.querySelector('#editor'),
		extensions: [StarterKit, Image, Link.configure({ openOnClick: false })],
		content: initial.content || '',
		editorProps: {
			attributes: {
				id: 'post-content',
				'aria-labelledby': 'editor-label',
				'aria-multiline': 'true',
				spellcheck: 'true',
			},
		},
	});

	let savedSnapshot = JSON.stringify({ title: initial.title, date: initial.date, content: initial.content || '' });
	let saveTimer = null;
	let savePromise = null;
	let saveAgain = false;
	let autoSaveFailed = false;
	let destroyed = false;
	const collect = () => ({
		title: titleInput.value.trim(),
		date: dateInput.value || initial.date,
		content: editor ? editor.getHTML() : initial.content || '',
	});
	const snapshot = (value = collect()) => JSON.stringify(value);
	const isDirty = () => snapshot() !== savedSnapshot;
	const markChanged = () => {
		if (destroyed) return;
		status.textContent = 'Есть несохранённые изменения';
		status.classList.add('is-dirty');
		autoSaveFailed = false;
		clearTimeout(saveTimer);
		saveTimer = window.setTimeout(() => persistDraft().catch(() => {}), 1200);
	};
	const persistDraft = () => {
		clearTimeout(saveTimer);
		if (savePromise) {
			saveAgain = true;
			return savePromise;
		}
		savePromise = (async () => {
			try {
				do {
					saveAgain = false;
					const current = collect();
					const currentSnapshot = snapshot(current);
					if (currentSnapshot === savedSnapshot) break;
					status.textContent = 'Guardando…';
					await request(`/api/admin/drafts/${encodeURIComponent(draftID)}`, {
						method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(current),
					});
					savedSnapshot = currentSnapshot;
					if (snapshot() !== savedSnapshot) saveAgain = true;
				} while (saveAgain);
				status.textContent = isDirty() ? 'Есть несохранённые изменения' : 'Все изменения сохранены';
				status.classList.toggle('is-dirty', isDirty());
				autoSaveFailed = false;
			} catch (error) {
				autoSaveFailed = true;
				status.textContent = 'Автосохранение не удалось — нажмите «Сохранить черновик»';
				if (error instanceof UnauthorizedError) showLogin(error.message);
				throw error;
			}
		})().finally(() => {
			savePromise = null;
			if (!destroyed && isDirty() && !autoSaveFailed) {
				saveTimer = window.setTimeout(() => persistDraft().catch(() => {}), 100);
			}
		});
		return savePromise;
	};
	const beforeUnload = (event) => {
		if (!isDirty()) return;
		event.preventDefault();
		event.returnValue = '';
	};
	window.addEventListener('beforeunload', beforeUnload);
	editorNavigationGuard = async () => {
		if (!isDirty()) return true;
		try {
			await persistDraft();
			return true;
		} catch {
			return window.confirm('No se pudo guardar el borrador. ¿Quieres salir y perder los últimos cambios?');
		}
	};
	editorCleanup = () => {
		destroyed = true;
		clearTimeout(saveTimer);
		window.removeEventListener('beforeunload', beforeUnload);
		editorNavigationGuard = null;
	};
	titleInput.addEventListener('input', markChanged);
	dateInput.addEventListener('change', markChanged);
	const updateToolbar = () => {
		const active = {
			bold: editor.isActive('bold'), italic: editor.isActive('italic'), strike: editor.isActive('strike'),
			h2: editor.isActive('heading', { level: 2 }), h3: editor.isActive('heading', { level: 3 }),
			bullet: editor.isActive('bulletList'), ordered: editor.isActive('orderedList'), quote: editor.isActive('blockquote'),
		};
		root.querySelectorAll('.toolbar [data-action]').forEach((button) => {
			const action = button.dataset.action;
			const canRun = action === 'undo' ? editor.can().undo() : action === 'redo' ? editor.can().redo() : true;
			button.disabled = !canRun;
			if (Object.hasOwn(active, action)) {
				button.setAttribute('aria-pressed', String(active[action]));
				button.classList.toggle('is-active', active[action]);
			}
		});
	};
	updateToolbar();
	editor.on('selectionUpdate', updateToolbar);
	editor.on('update', () => {
		markChanged();
		updateToolbar();
	});
	root.querySelectorAll('[data-action]').forEach((button) => {
		button.addEventListener('click', () => {
			const chain = editor.chain().focus();
			switch (button.dataset.action) {
			case 'undo': chain.undo().run(); break;
			case 'redo': chain.redo().run(); break;
			case 'bold': chain.toggleBold().run(); break;
			case 'italic': chain.toggleItalic().run(); break;
			case 'strike': chain.toggleStrike().run(); break;
			case 'h2': chain.toggleHeading({ level: 2 }).run(); break;
			case 'h3': chain.toggleHeading({ level: 3 }).run(); break;
			case 'bullet': chain.toggleBulletList().run(); break;
			case 'ordered': chain.toggleOrderedList().run(); break;
			case 'quote': chain.toggleBlockquote().run(); break;
			case 'link': {
				const href = window.prompt('Dirección del enlace (https://…)');
				if (href) chain.setLink({ href }).run();
				break;
			}
			}
		});
	});
	const fileInput = root.querySelector('#image-file');
	root.querySelector('#image-button').addEventListener('click', () => fileInput.click());
	fileInput.addEventListener('change', async () => {
		if (!fileInput.files.length) return;
		root.querySelector('#editor-help').textContent = 'Subiendo imagen…';
		const form = new FormData();
		form.append('image', fileInput.files[0]);
		try {
			const result = await request('/api/admin/uploads', { method: 'POST', body: form });
			if (editor) editor.chain().focus().setImage({ src: result.url }).run();
			root.querySelector('#editor-help').textContent = 'Imagen insertada. El borrador se guarda automáticamente.';
		} catch (error) {
			if (error instanceof UnauthorizedError) showLogin(error.message);
			else root.querySelector('#editor-help').textContent = error.message || 'No se pudo subir la imagen.';
		} finally {
			fileInput.value = '';
		}
	});
	saveButton.addEventListener('click', async () => {
		saveButton.disabled = true;
		errorBox.textContent = '';
		try {
			await persistDraft();
		} catch (error) {
			if (!(error instanceof UnauthorizedError)) errorBox.textContent = error.message;
		} finally {
			saveButton.disabled = false;
		}
	});
	previewButton.addEventListener('click', async () => {
		previewButton.disabled = true;
		errorBox.textContent = '';
		try {
			const current = collect();
			const result = await request('/api/admin/preview', {
				method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(current),
			});
			root.querySelector('#preview-title').textContent = result.title;
			const previewDate = root.querySelector('#preview-date');
			previewDate.textContent = result.date || '';
			previewDate.hidden = !result.date;
			root.querySelector('#preview-content').innerHTML = result.content;
			preview.showModal();
		} catch (error) {
			if (error instanceof UnauthorizedError) showLogin(error.message);
			else errorBox.textContent = error.message;
		} finally {
			previewButton.disabled = false;
		}
	});
	root.querySelector('#close-preview').addEventListener('click', () => preview.close());
	discardButton.addEventListener('click', async () => {
		const message = editing
			? '¿Eliminar los cambios en borrador? La versión publicada seguirá intacta.'
			: '¿Eliminar este borrador?';
		if (!window.confirm(message)) return;
		discardButton.disabled = true;
		try {
			clearTimeout(saveTimer);
			if (savePromise) await savePromise.catch(() => {});
			await request(`/api/admin/drafts/${encodeURIComponent(draftID)}`, { method: 'DELETE' });
			destroyEditor();
			nextNotice = editing ? 'Cambios descartados; la versión publicada no se modificó.' : 'Borrador eliminado.';
			navigate('/admin');
		} catch (error) {
			if (error instanceof UnauthorizedError) showLogin(error.message);
			else {
				errorBox.textContent = error.message;
				discardButton.disabled = false;
			}
		}
	});
	root.querySelector('#post-form').addEventListener('submit', async (event) => {
		event.preventDefault();
		publishButton.disabled = true;
		saveButton.disabled = true;
		discardButton.disabled = true;
		errorBox.textContent = '';
		try {
			await persistDraft();
			await request(`/api/admin/drafts/${encodeURIComponent(draftID)}/publish`, { method: 'POST' });
			destroyEditor();
			nextNotice = editing ? 'Cambios publicados.' : 'Artículo publicado.';
			navigate('/admin');
		} catch (error) {
			if (error instanceof UnauthorizedError) showLogin(error.message);
			else {
				errorBox.textContent = error.message;
				publishButton.disabled = false;
				saveButton.disabled = false;
				discardButton.disabled = false;
			}
		}
	});
}

if (window.location.pathname === '/admin/login') navigate('/admin', true);
else renderRoute();
