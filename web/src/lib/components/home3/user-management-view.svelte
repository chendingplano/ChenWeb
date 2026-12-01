<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import { Eye, EyeOff } from '@lucide/svelte';
	import {
		createManagedUser,
		deleteManagedUser,
		listManagedRoles,
		listManagedUsers,
		updateManagedUser,
		type ManagedRole,
		type ManagedUsersResult,
		type ManagedUser
	} from '$lib/services/userManagementService';

	type UserRow = {
		id: string;
		name: string;
		email: string;
		phone: string;
		firstName: string;
		lastName: string;
		status: 'active' | 'inactive' | 'trial';
		admin: boolean;
		roles: string[];
	};

	type EditDraft = {
		id: string;
		email: string;
		phone: string;
		firstName: string;
		lastName: string;
		status: UserRow['status'];
		admin: boolean;
		roles: string;
	};

	type RoleOption = {
		key: string;
		label: string;
		description: string;
		status: string;
	};

	let { darkMode = true }: { darkMode?: boolean } = $props();

	let managedUsers = $state<ManagedUser[]>([]);
	let users = $state<UserRow[]>([]);
	let loading = $state(true);
	let saving = $state(false);
	let deletingId = $state<string | null>(null);
	let error = $state<string | null>(null);
	let success = $state<string | null>(null);
	let rolesLoading = $state(true);
	let roleMenuOpen = $state(false);
	let roleOptions = $state<RoleOption[]>([]);
	let editDialogOpen = $state(false);
	let creating = $state(false);
	let initialPassword = $state('');
	let passwordVisible = $state(false);
	let canManageAll = $state(false);
	let userScope = $state<'all' | 'self'>('all');
	let editDraft = $state<EditDraft>({
		id: '',
		email: '',
		phone: '',
		firstName: '',
		lastName: '',
		status: 'active',
		admin: false,
		roles: ''
	});

	function normalizeRoles(raw: string, admin: boolean): string[] {
		const roles = Array.from(
			new Set(
				raw
					.split(',')
					.map((role) => role.trim().toLowerCase())
					.filter(Boolean)
			)
		).sort();
		if (admin && !roles.includes('admin')) roles.unshift('admin');
		if (!admin) return roles.filter((role) => role !== 'admin');
		return Array.from(new Set(roles)).sort();
	}

	function displayName(user: ManagedUser): string {
		const fullName = [user.first_name, user.last_name].map((part) => part?.trim()).filter(Boolean).join(' ');
		return fullName || user.name?.trim() || user.email?.trim() || user.id;
	}

	function mapStatus(user: ManagedUser): UserRow['status'] {
		if (user.user_status && user.user_status !== 'active') return 'inactive';
		if (user.roles?.includes('trial')) return 'trial';
		return 'active';
	}

	function mapUser(user: ManagedUser): UserRow {
		const roles = normalizeRoles((user.roles ?? []).join(','), Boolean(user.admin));
		return {
			id: user.id,
			name: displayName(user),
			email: user.email,
			phone: user.user_mobile ?? '',
			firstName: user.first_name ?? '',
			lastName: user.last_name ?? '',
			status: mapStatus(user),
			admin: Boolean(user.admin),
			roles
		};
	}

	function syncUsers() {
		users = managedUsers.map(mapUser).sort((a, b) => a.name.localeCompare(b.name));
	}

	function roleLabel(key: string): string {
		return roleOptions.find((role) => role.key === key)?.label ?? key;
	}

	function selectedRoleKeys(): string[] {
		return normalizeRoles(editDraft.roles, editDraft.admin);
	}

	function availableRoleOptions(): RoleOption[] {
		const selected = new Set(selectedRoleKeys());
		return roleOptions.filter((role) => !selected.has(role.key));
	}

	async function loadUsers() {
		loading = true;
		error = null;
		try {
			const result: ManagedUsersResult = await listManagedUsers();
			managedUsers = result.users;
			canManageAll = result.can_manage_all;
			userScope = result.scope;
			syncUsers();
		} catch (err) {
			error = err instanceof Error ? err.message : m.user_management_failed_to_load_users();
		} finally {
			loading = false;
		}
	}

	async function loadRoles() {
		rolesLoading = true;
		try {
			const roles = await listManagedRoles();
			roleOptions = roles;
		} catch (err) {
			error = err instanceof Error ? err.message : m.user_management_failed_to_load_roles();
		} finally {
			rolesLoading = false;
		}
	}

	function startCreate() {
  creating = true;
  initialPassword = '';
		passwordVisible = false;
  error = null;
  success = null;
  editDraft = { id: '', email: '', phone: '', firstName: '', lastName: '', status: 'active', admin: false, roles: '' };
  roleMenuOpen = false;
  editDialogOpen = true;
 }

	function startEdit(user: UserRow) {
		creating = false;
		initialPassword = '';
		passwordVisible = false;
		success = null;
		error = null;
		editDraft = {
			id: user.id,
			email: user.email,
			phone: user.phone,
			firstName: user.firstName,
			lastName: user.lastName,
			status: user.status,
			admin: user.admin,
			roles: user.roles.join(', ')
		};
		editDialogOpen = true;
		roleMenuOpen = false;
	}

	function canEditRolesAndStatus(): boolean {
		return canManageAll;
	}

	function closeEditDialog() {
		if (saving) return;
		editDialogOpen = false;
		initialPassword = '';
		passwordVisible = false;
		roleMenuOpen = false;
	}

	function addRole(key: string) {
		const next = normalizeRoles(`${editDraft.roles},${key}`, editDraft.admin || key === 'admin');
		editDraft.roles = next.join(', ');
		if (key === 'admin') {
			editDraft.admin = true;
		}
		roleMenuOpen = false;
	}

	function removeRoleChip(key: string) {
		editDraft.roles = selectedRoleKeys().filter((role) => role !== key).join(', ');
		if (key === 'admin') {
			editDraft.admin = false;
		}
	}

	function toggleAdminRole(enabled: boolean) {
		editDraft.admin = enabled;
		const nextRoles = new Set(selectedRoleKeys());
		if (enabled) {
			nextRoles.add('admin');
		} else {
			nextRoles.delete('admin');
		}
		editDraft.roles = Array.from(nextRoles).sort().join(', ');
	}

	async function submitEdit() {
		saving = true;
		success = null;
		error = null;
		try {
			const input = {
				first_name: editDraft.firstName.trim(),
				last_name: editDraft.lastName.trim(),
				status: editDraft.status,
				admin: editDraft.admin,
				roles: normalizeRoles(editDraft.roles, editDraft.admin)
			};
			const updated = creating
				? await createManagedUser({ ...input, email: editDraft.email.trim(), password: initialPassword })
				: await updateManagedUser(editDraft.id, input);
			managedUsers = creating ? [...managedUsers, updated] : managedUsers.map((user) => (user.id === updated.id ? updated : user));
			syncUsers();
			editDialogOpen = false;
			initialPassword = '';
		passwordVisible = false;
			success = creating ? m.user_management_created_account({ email: updated.email }) : m.user_management_updated_account({ email: updated.email });
		} catch (err) {
			error = err instanceof Error ? err.message : m.user_management_failed_to_update_user();
		} finally {
			saving = false;
		}
	}

	async function removeUser(user: UserRow) {
		if (!confirm(m.user_management_delete_user({ email: user.email }))) return;
		deletingId = user.id;
		success = null;
		error = null;
		try {
			await deleteManagedUser(user.id);
			managedUsers = managedUsers.filter((entry) => entry.id !== user.id);
			syncUsers();
			success = m.user_management_deleted_account({ email: user.email });
		} catch (err) {
			error = err instanceof Error ? err.message : m.user_management_failed_to_delete_user();
		} finally {
			deletingId = null;
		}
	}

	onMount(() => {
		void loadUsers();
		void loadRoles();
	});

	const pageBg = $derived(darkMode ? '#0F1320' : '#F7F8FA');
	const card = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	const panel = $derived(darkMode ? '#151A29' : '#FDFDFD');
	const border = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	const heading = $derived(darkMode ? '#E2E8F0' : '#111827');
	const sub = $derived(darkMode ? '#94A3B8' : '#6B7280');
	const btn = $derived(darkMode ? '#6366F1' : '#4F46E5');
	const danger = '#dc2626';
	const overlay = $derived('rgba(4, 10, 22, 0.72)');
	const inputBg = $derived(darkMode ? '#0F1320' : '#F7F8FA');
</script>

<div
	class="wrap select-text"
	style:--page={pageBg}
	style:--card={card}
	style:--panel={panel}
	style:--border={border}
	style:--heading={heading}
	style:--sub={sub}
	style:--btn={btn}
	style:--danger={danger}
	style:--overlay={overlay}
	style:--input-bg={inputBg}
>
	<header class="toolbar">
		<div>
			<h2>{m.user_management_user_management()}</h2>
			<p class="muted">
				{canManageAll
					? m.user_management_view_live_kratos_backed_users()
					: m.user_management_view_your_kratos_backed_account()}
			</p>
		</div>
		{#if canManageAll}
			<button class="primary" onclick={startCreate}>
				{m.user_management_add_user()}
			</button>
		{/if}
	</header>

	{#if success}
		<div class="success" role="status">{success}</div>
	{/if}

	<div class="summary-grid">
		<div class="summary-card">
			<div class="summary-label">{userScope === 'self' ? m.user_management_visible_users() : m.user_management_total_users()}</div>
			<div class="summary-value">{users.length}</div>
		</div>
		<div class="summary-card">
			<div class="summary-label">{m.user_management_admins()}</div>
			<div class="summary-value">{users.filter((user) => user.admin).length}</div>
		</div>
		<div class="summary-card">
			<div class="summary-label">{m.user_management_trial_users()}</div>
			<div class="summary-value">{users.filter((user) => user.status === 'trial').length}</div>
		</div>
	</div>

	{#if error}
		<div class="error" role="alert">{error}</div>
	{/if}

	<div class="table-card">
		<table>
			<thead>
				<tr>
					<th>{m.user_management_user_id()}</th>
						<th>{m.user_management_first_name()}</th>
					<th>{m.user_management_last_name()}</th>
					<th>{m.user_management_email()}</th>
					<th>{m.user_management_phone()}</th>
					<th>{m.user_management_status()}</th>
					<th>{m.user_management_roles()}</th>
					<th>{m.user_management_actions()}</th>
				</tr>
			</thead>
			<tbody>
				{#if loading}
					<tr>
						<td colspan="8" class="empty-state">{m.user_management_loading_users_from_kratos()}</td>
					</tr>
				{:else if users.length === 0}
					<tr>
						<td colspan="8" class="empty-state">{m.user_management_no_kratos_users_were_returned()}</td>
					</tr>
				{:else}
				{#each users as user (user.id)}
					<tr>
						<td class="user-id">{user.id}</td>
						<td>{user.firstName || '—'}</td>
						<td>{user.lastName || '—'}</td>
						<td>{user.email || '—'}</td>
						<td>{user.phone || '—'}</td>
						<td><span class="status">{user.status}</span></td>
						<td>
							<div class="chips">
								{#each user.roles as role}
									<span class="chip">{role}</span>
								{/each}
								{#if user.roles.length === 0}
									<span class="chip chip-muted">{m.user_management_no_roles()}</span>
								{/if}
							</div>
						</td>
						<td>
							<div class="row-actions">
								<button class="link" onclick={() => startEdit(user)}>{m.user_management_edit()}</button>
								{#if canManageAll}
									<button class="danger-link" onclick={() => removeUser(user)} disabled={deletingId === user.id}>
										{deletingId === user.id ? m.user_management_deleting() : m.user_management_delete()}
									</button>
								{/if}
							</div>
						</td>
					</tr>
				{/each}
				{/if}
			</tbody>
		</table>
	</div>

{#if editDialogOpen}
	<div
		class="dialog-backdrop"
		role="button"
		tabindex="-1"
		onclick={closeEditDialog}
		onkeydown={(event) => event.key === 'Escape' && closeEditDialog()}
	>
		<div
			class="dialog"
			role="dialog"
			aria-modal="true"
			aria-label={creating ? m.user_management_add_user() : m.user_management_edit_user()}
			tabindex="-1"
			onclick={(event) => event.stopPropagation()}
			onkeydown={(event) => event.stopPropagation()}
		>
			<div class="dialog-head">
				<div>
					<div class="dialog-title">{creating ? m.user_management_add_user() : m.user_management_edit_account()}</div>
					<div class="dialog-subtitle">{creating ? m.user_management_create_help() : m.user_management_use_the_email_or_phone()}</div>
				</div>
				<button type="button" class="ghost" onclick={closeEditDialog} disabled={saving}>{m.user_management_close()}</button>
			</div>
			{#if error}
				<div class="dialog-error" role="alert">{error}</div>
			{/if}
			<form id="managed-user-form" class="dialog-body" onsubmit={(event) => { event.preventDefault(); void submitEdit(); }}>
				<label>
					<span>{m.user_management_email_address()}</span>
					{#if creating}
						<input type="email" bind:value={editDraft.email} required autocomplete="off" />
					{:else}
						<input value={editDraft.email} readonly />
					{/if}
				</label>
				<label>
					<span>{creating ? m.user_management_initial_password() : m.user_management_phone()}</span>
					{#if creating}
						<div class="password-field">
							<input id="managed-user-password" type={passwordVisible ? 'text' : 'password'} bind:value={initialPassword} required autocomplete="new-password" aria-label={m.user_management_initial_password()} />
							<button
								type="button"
								class="password-toggle"
								aria-label={passwordVisible ? m.user_management_hide_password() : m.user_management_show_password()}
								title={passwordVisible ? m.user_management_hide_password() : m.user_management_show_password()}
								aria-controls="managed-user-password"
								aria-pressed={passwordVisible}
								onclick={() => (passwordVisible = !passwordVisible)}
							>
								{#if passwordVisible}<EyeOff size={18} aria-hidden="true" />{:else}<Eye size={18} aria-hidden="true" />{/if}
							</button>
						</div>
					{:else}
						<input value={editDraft.phone || m.user_management_no_phone_on_file()} readonly />
					{/if}
				</label>
				<label>
					<span>{m.user_management_first_name()}</span>
					<input bind:value={editDraft.firstName} placeholder={m.user_management_chen()} />
				</label>
				<label>
					<span>{m.user_management_last_name()}</span>
					<input bind:value={editDraft.lastName} placeholder={m.user_management_ding()} />
				</label>
				<label>
					<span>{m.user_management_status()}</span>
					<select bind:value={editDraft.status} disabled={!canEditRolesAndStatus()}>
						<option value="active">{m.user_management_active()}</option>
						<option value="inactive">{m.user_management_inactive()}</option>
						<option value="trial">{m.user_management_trial()}</option>
					</select>
				</label>
				<label class="toggle">
					<span>{m.user_management_admin()}</span>
					<input
						type="checkbox"
						checked={editDraft.admin}
						disabled={!canEditRolesAndStatus()}
						onchange={(event) => toggleAdminRole((event.currentTarget as HTMLInputElement).checked)}
					/>
				</label>
				<div class="wide role-picker">
					<span>{m.user_management_roles()}</span>
					<div class="role-picker-shell">
						<div class="role-chip-list">
							{#each selectedRoleKeys() as roleKey (roleKey)}
								<button
									type="button"
									class="role-chip"
									onclick={() => canEditRolesAndStatus() && removeRoleChip(roleKey)}
									disabled={!canEditRolesAndStatus()}
								>
									{roleLabel(roleKey)}
									<span aria-hidden="true">x</span>
								</button>
							{/each}
							{#if selectedRoleKeys().length === 0}
								<span class="role-placeholder">{m.user_management_no_explicit_roles_selected()}</span>
							{/if}
						</div>
						<div class="role-menu-wrap">
							<button
								type="button"
								class="ghost role-menu-toggle"
								onclick={() => (roleMenuOpen = !roleMenuOpen)}
								disabled={rolesLoading || !canEditRolesAndStatus()}
							>
								{rolesLoading ? m.user_management_loading_roles() : roleMenuOpen ? m.user_management_close_roles() : m.user_management_add_role()}
							</button>
							{#if roleMenuOpen}
								<div class="role-menu">
									{#each availableRoleOptions() as role (role.key)}
										<button type="button" class="role-menu-item" onclick={() => addRole(role.key)}>
											<strong>{role.label}</strong>
											<span>{role.key}</span>
										</button>
									{:else}
										<div class="role-menu-empty">{m.user_management_no_additional_roles_available()}</div>
									{/each}
								</div>
							{/if}
						</div>
					</div>
				</div>
			</form>
			<div class="dialog-foot">
				<button type="button" class="ghost" onclick={closeEditDialog} disabled={saving}>{m.user_management_cancel()}</button>
				<button type="submit" form="managed-user-form" class="primary" disabled={saving}>
					{saving ? m.user_management_saving() : creating ? m.user_management_add_user() : m.user_management_save_changes()}
				</button>
			</div>
		</div>
	</div>
{/if}
</div>

<style>
	.wrap {
		display: flex;
		flex-direction: column;
		gap: 16px;
		user-select: text;
		background: var(--page);
		min-height: 100%;
		padding: 16px 20px 32px;
	}
	.toolbar, .summary-grid, .row-actions, .chips {
		display: flex;
	}
	.toolbar {
		justify-content: space-between;
		align-items: flex-end;
		gap: 16px;
	}
	h2 { margin: 0; font-size: 20px; color: var(--heading); }
	.muted { margin: 4px 0 0; color: var(--sub); font-size: 12px; }
	.primary, .link, .danger-link {
		border-radius: 8px;
		cursor: pointer;
		font-size: 13px;
	}
	.primary {
		background: var(--btn);
		border: none;
		color: white;
		font-weight: 600;
		padding: 8px 14px;
	}
	.summary-grid {
		gap: 16px;
		flex-wrap: wrap;
	}
	.summary-card, .table-card {
		background: var(--card);
		border: 1px solid var(--border);
		border-radius: 16px;
	}
	.summary-card {
		min-width: 170px;
		padding: 16px;
	}
	.summary-label {
		color: var(--sub);
		font-size: 11px;
		letter-spacing: 0.12em;
		text-transform: uppercase;
	}
	.summary-value {
		color: var(--heading);
		font-size: 28px;
		font-weight: 700;
		margin-top: 6px;
	}
	.error {
		background: color-mix(in srgb, var(--danger) 14%, transparent);
		border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent);
		border-radius: 12px;
		color: var(--danger);
		padding: 12px 14px;
	}
	.success {
		background: color-mix(in srgb, #16a34a 14%, transparent);
		border: 1px solid color-mix(in srgb, #16a34a 35%, transparent);
		border-radius: 12px;
		color: #22c55e;
		padding: 12px 14px;
	}
	.dialog-error {
		background: color-mix(in srgb, var(--danger) 14%, transparent);
		border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent);
		border-radius: 12px;
		color: var(--danger);
		padding: 12px 14px;
		margin: 16px 20px 0;
	}
	.table-card {
		overflow: hidden;
	}
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th, td {
		border-top: 1px solid var(--border);
		padding: 14px 16px;
		text-align: left;
		vertical-align: top;
	}
	th {
		border-top: none;
		color: var(--sub);
		font-size: 11px;
		letter-spacing: 0.12em;
		text-transform: uppercase;
	}
	.user-id {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 12px;
		word-break: break-all;
	}
	.status, .chip {
		display: inline-flex;
		align-items: center;
		border-radius: 999px;
		padding: 5px 10px;
		font-size: 12px;
	}
	.status {
		background: color-mix(in srgb, var(--btn) 16%, transparent);
		color: var(--btn);
	}
	.chips {
		flex-wrap: wrap;
		gap: 8px;
	}
	.chip {
		background: var(--panel);
		border: 1px solid var(--border);
		color: var(--heading);
	}
	.chip-muted {
		color: var(--sub);
	}
	.row-actions {
		gap: 12px;
	}
	.link, .danger-link {
		background: transparent;
		border: none;
		padding: 0;
	}
	.link { color: var(--btn); }
	.danger-link { color: var(--danger); }
	.link:disabled, .danger-link:disabled, .ghost:disabled, .primary:disabled {
		cursor: default;
		opacity: 0.55;
	}
	.empty-state {
		color: var(--sub);
		padding: 32px 16px;
		text-align: center;
	}
	.dialog-backdrop {
		position: fixed;
		inset: 0;
		z-index: 70;
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 24px;
		background: var(--overlay, rgba(4, 10, 22, 0.72));
	}
	.dialog {
		width: min(640px, 100%);
		background: var(--card);
		border: 1px solid var(--border);
		border-radius: 20px;
		box-shadow: 0 24px 90px rgba(0, 0, 0, 0.34);
	}
	.dialog-head, .dialog-foot {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		padding: 18px 20px;
	}
	.dialog-head {
		border-bottom: 1px solid var(--border);
	}
	.dialog-title {
		color: var(--heading);
		font-size: 18px;
		font-weight: 700;
	}
	.dialog-subtitle {
		color: var(--sub);
		font-size: 12px;
		margin-top: 4px;
	}
	.dialog-body {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 14px;
		padding: 20px;
	}
	.dialog-body label,
	.dialog-body .role-picker {
		display: flex;
		flex-direction: column;
		gap: 6px;
		color: var(--sub);
		font-size: 12px;
	}
	.dialog-body .wide {
		grid-column: 1 / -1;
	}
	.dialog-body input,
	.dialog-body select {
		background: var(--input-bg, var(--panel));
		border: 1px solid var(--border);
		border-radius: 10px;
		color: var(--heading);
		font-size: 13px;
		padding: 10px 12px;
	}
	.password-field {
		position: relative;
	}
	.password-field input {
		width: 100%;
		box-sizing: border-box;
		padding-right: 44px;
	}
	.password-toggle {
		position: absolute;
		top: 0;
		right: 0;
		bottom: 0;
		width: 40px;
		display: flex;
		align-items: center;
		justify-content: center;
		border: none;
		border-radius: 8px;
		background: transparent;
		color: var(--sub);
		cursor: pointer;
	}
	.password-toggle:hover { color: var(--heading); }
	.password-toggle:focus-visible { outline: 2px solid var(--btn); outline-offset: -3px; }
	.dialog-body .toggle {
		justify-content: flex-end;
	}
	.dialog-body .toggle input {
		width: 18px;
		height: 18px;
		padding: 0;
	}
	.role-picker-shell {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.role-chip-list {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		min-height: 42px;
		padding: 10px 12px;
		background: var(--input-bg, var(--panel));
		border: 1px solid var(--border);
		border-radius: 10px;
	}
	.role-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		border: 1px solid var(--border);
		border-radius: 999px;
		padding: 4px 10px;
		background: var(--panel);
		color: var(--heading);
		cursor: pointer;
	}
	.role-placeholder {
		color: var(--sub);
		font-size: 12px;
	}
	.role-menu-wrap {
		position: relative;
		display: flex;
		justify-content: flex-start;
	}
	.role-menu-toggle {
		min-width: 120px;
	}
	.role-menu {
		position: absolute;
		top: calc(100% + 8px);
		left: 0;
		z-index: 4;
		width: min(320px, 100%);
		background: var(--card);
		border: 1px solid var(--border);
		border-radius: 14px;
		box-shadow: 0 18px 40px rgba(0, 0, 0, 0.28);
		padding: 8px;
	}
	.role-menu-item {
		width: 100%;
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 2px;
		border: none;
		background: transparent;
		color: var(--heading);
		padding: 10px 12px;
		border-radius: 10px;
		cursor: pointer;
	}
	.role-menu-item:hover {
		background: var(--panel);
	}
	.role-menu-item span {
		color: var(--sub);
		font-size: 12px;
	}
	.role-menu-empty {
		padding: 12px;
		color: var(--sub);
		font-size: 12px;
	}
	.dialog-foot {
		border-top: 1px solid var(--border);
		justify-content: flex-end;
	}
	.ghost {
		background: transparent;
		border: 1px solid var(--border);
		color: var(--heading);
		padding: 8px 14px;
		border-radius: 10px;
		cursor: pointer;
	}
	@media (max-width: 720px) {
		.dialog-body {
			grid-template-columns: 1fr;
		}
	}
</style>
