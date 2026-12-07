<script lang="ts">
	// The Cloud File driver's download page (openspec cloud-file-driver, sync-driver-distribution):
	// the newest file for each system with its fingerprint, how to check the fingerprint, and how
	// to open a program that Apple and Microsoft have not signed. Opened from Cloud Files → Devices.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { filesApi, type DriverFile } from './explorer-api';
	import { fileErrorText } from './explorer-messages';

	let { anchor, darkMode = false, onclose }: { anchor?: DOMRect; darkMode?: boolean; onclose: () => void } = $props();

	let dialog = $state<HTMLDialogElement | undefined>();
	let files = $state<DriverFile[]>([]);
	let loaded = $state(false);
	let error = $state('');
	const titleID = `fexp-driver-${Math.random().toString(36).slice(2)}`;

	/** The newest file for each system and architecture; the server lists newest first. */
	function newest(list: DriverFile[]): DriverFile[] {
		const seen = new Set<string>();
		return list.filter((f) => {
			const k = `${f.os}-${f.arch}`;
			if (seen.has(k)) return false;
			seen.add(k);
			return true;
		});
	}

	function systemName(f: DriverFile): string {
		if (f.os === 'darwin') return f.arch === 'arm64' ? m.fexp_drv_mac_arm() : m.fexp_drv_mac_intel();
		if (f.os === 'windows') return m.fexp_drv_windows();
		return f.arch === 'arm64' ? m.fexp_drv_linux_arm() : m.fexp_drv_linux_x86();
	}

	// A download command for a terminal. The latest link always gives the newest version.
	function curlCommand(f: DriverFile): string {
		const url = `${window.location.origin}/api/v1/sync/driver/latest/${f.os}-${f.arch}`;
		return f.os === 'windows' ? `curl.exe -f -o semos-sync.exe ${url}` : `curl -f -o semos-sync ${url}`;
	}

	onMount(async () => {
		dialog?.showModal();
		try {
			const res = await filesApi.driverReleases();
			files = newest(res.files);
		} catch (e) {
			error = fileErrorText(e);
		} finally {
			loaded = true;
		}
	});

	function close() {
		dialog?.close();
		onclose();
	}
</script>

<dialog
	bind:this={dialog}
	class:dark={darkMode}
	aria-labelledby={titleID}
	data-cid="r-28"
	oncancel={(event) => {
		event.preventDefault();
		close();
	}}
>
	<header use:movableDialog={anchor}>
		<h2 id={titleID}>{m.fexp_drv_title()}</h2>
	</header>
	<div class="body">
		<p>{m.fexp_drv_intro()}</p>
		{#if error}<p class="error">{error}</p>{/if}
		{#if !loaded}
			<p class="note">{m.fexp_loading()}</p>
		{:else if !error && !files.length}
			<p class="note">{m.fexp_drv_not_published()}</p>
		{:else if files.length}
			<table>
				<thead>
					<tr>
						<th>{m.fexp_drv_col_system()}</th>
						<th>{m.fexp_drv_col_version()}</th>
						<th>{m.fexp_drv_col_size()}</th>
						<th>{m.fexp_drv_col_fingerprint()}</th>
						<th></th>
					</tr>
				</thead>
				<tbody>
					{#each files as f (f.name)}
						<tr>
							<td class="nowrap">{systemName(f)}</td>
							<td>{f.version}</td>
							<td class="nowrap">{m.fexp_size_mb({ count: (f.size / (1 << 20)).toFixed(1) })}</td>
							<td><code class="sum">{f.sha256}</code></td>
							<td><a href={f.url} download={f.name}>{m.fexp_drv_download()}</a></td>
						</tr>
					{/each}
				</tbody>
			</table>
			<h3>{m.fexp_drv_terminal_title()}</h3>
			<p>{m.fexp_drv_terminal_intro()}</p>
			<ul>
				{#each files as f (f.name)}
					<li>{systemName(f)}<br /><code class="sum">{curlCommand(f)}</code></li>
				{/each}
			</ul>
			<h3>{m.fexp_drv_check_title()}</h3>
			<p>{m.fexp_drv_check_intro()}</p>
			<ul>
				<li>{m.fexp_drv_check_mac()} <code>shasum -a 256 semos-sync-…</code></li>
				<li>{m.fexp_drv_check_linux()} <code>sha256sum semos-sync-…</code></li>
				<li>{m.fexp_drv_check_windows()} <code>Get-FileHash semos-sync-….exe</code></li>
			</ul>
			<h3>{m.fexp_drv_start_title()}</h3>
			<ul>
				<li>{m.fexp_drv_start_mac()}</li>
				<li>{m.fexp_drv_start_linux()}</li>
				<li>{m.fexp_drv_start_windows()}</li>
			</ul>
			<p>{m.fexp_drv_sign_in()} <code>semos-sync login</code></p>
		{/if}
	</div>
	<footer>
		<button type="button" onclick={close}>{m.fexp_close()}</button>
	</footer>
</dialog>

<style>
	dialog {
		position: fixed;
		box-sizing: border-box;
		width: min(820px, calc(100vw - 16px));
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		padding: 0;
		overflow: auto;
		resize: both;
		user-select: text;
		background: #ffffff;
		color: #1f2430;
		border: 1px solid #d6dae3;
		border-radius: 10px;
		box-shadow: 0 16px 40px #0d080540;
	}
	dialog.dark {
		background: #1a202b;
		color: #e8ebf1;
		border-color: #343c4b;
	}
	header {
		padding: 10px 14px;
		border-bottom: 1px solid #8884;
		cursor: move;
		user-select: none;
	}
	h2 {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
	}
	h3 {
		margin: 14px 0 4px;
		font-size: 13px;
		font-weight: 600;
	}
	.body {
		padding: 10px 14px;
		font-size: 12px;
		line-height: 1.5;
	}
	table {
		width: 100%;
		margin-top: 8px;
		border-collapse: collapse;
	}
	th {
		text-align: left;
		font-weight: 600;
		padding: 4px;
		border-bottom: 1px solid #8886;
	}
	td {
		padding: 5px 4px;
		vertical-align: top;
		border-bottom: 1px solid #8883;
	}
	.nowrap {
		white-space: nowrap;
	}
	code {
		font-family: ui-monospace, monospace;
		font-size: 11px;
	}
	.sum {
		word-break: break-all;
	}
	a {
		color: #2563eb;
	}
	ul {
		margin: 4px 0;
		padding-left: 18px;
	}
	.note {
		opacity: 0.75;
	}
	.error {
		color: #e5484d;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		padding: 10px 14px;
		border-top: 1px solid #8884;
	}
	footer button {
		padding: 4px 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
	}
</style>
