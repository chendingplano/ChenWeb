<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';

	let { darkMode = true }: { darkMode: boolean } = $props();

	type FastEvolveConfig = {
		scope: string;
		host: string;
		ssh_host: string;
		ssh_port: number;
		ssh_user: string;
		checkout_path: string;
		venv_path: string;
		workspace_root: string;
		coding_agent: string;
		init_explorer_model: string;
		task_executor_model: string;
		meta_guidance_model: string;
		dashboard_host: string;
		dashboard_port: number;
		max_total_tasks: number;
		max_time_seconds: number | null;
		lineage_root_number: number;
		max_concurrent_tasks: number;
		p_exploit: number;
		inspiration_sample_num: number;
		plateau_window: number;
		plateau_patience: number;
		meta_evolve_enabled: boolean;
		guidance_num_to_generate: number;
		guidance_max_uses: number;
		notes_enabled: boolean;
		warmup_tasks: number;
		updated_at?: string;
	};

	type ModelOption = {
		key: string;
		model_type: string;
		model_name: string;
	};

	const defaults: FastEvolveConfig = {
		scope: 'default',
		host: 'linux-96',
		ssh_host: 'plano96',
		ssh_port: 8822,
		ssh_user: 'cding',
		checkout_path: '/home/cding/ThirdParty/FAST-Evolve',
		venv_path: '/home/cding/ThirdParty/FAST-Evolve/.venv',
		workspace_root: '',
		coding_agent: '',
		init_explorer_model: '',
		task_executor_model: '',
		meta_guidance_model: '',
		dashboard_host: '127.0.0.1',
		dashboard_port: 4000,
		max_total_tasks: 100,
		max_time_seconds: null,
		lineage_root_number: 4,
		max_concurrent_tasks: 4,
		p_exploit: 0.7,
		inspiration_sample_num: 3,
		plateau_window: 5,
		plateau_patience: 4,
		meta_evolve_enabled: true,
		guidance_num_to_generate: 3,
		guidance_max_uses: 2,
		notes_enabled: true,
		warmup_tasks: 10
	};

	let host = $state(defaults.host);
	let sshHost = $state(defaults.ssh_host);
	let sshPort = $state(defaults.ssh_port);
	let sshUser = $state(defaults.ssh_user);
	let checkoutPath = $state(defaults.checkout_path);
	let venvPath = $state(defaults.venv_path);
	let workspaceRoot = $state(defaults.workspace_root);
	let codingAgent = $state(defaults.coding_agent);
	let initExplorerModel = $state(defaults.init_explorer_model);
	let taskExecutorModel = $state(defaults.task_executor_model);
	let metaGuidanceModel = $state(defaults.meta_guidance_model);
	let llmModels = $state<ModelOption[]>([]);
	let dashboardHost = $state(defaults.dashboard_host);
	let dashboardPort = $state(defaults.dashboard_port);

	let maxTotalTasks = $state(defaults.max_total_tasks);
	let maxTimeSeconds = $state('');
	let lineageRootNumber = $state(defaults.lineage_root_number);
	let maxConcurrentTasks = $state(defaults.max_concurrent_tasks);
	let pExploit = $state(defaults.p_exploit);
	let inspirationSampleNum = $state(defaults.inspiration_sample_num);
	let plateauWindow = $state(defaults.plateau_window);
	let plateauPatience = $state(defaults.plateau_patience);
	let metaEvolveEnabled = $state(defaults.meta_evolve_enabled);
	let guidanceNumToGenerate = $state(defaults.guidance_num_to_generate);
	let guidanceMaxUses = $state(defaults.guidance_max_uses);
	let notesEnabled = $state(defaults.notes_enabled);
	let warmupTasks = $state(defaults.warmup_tasks);
	let updatedAt = $state('');

	let loaded = $state(false);
	let loading = $state(true);
	let saving = $state(false);
	let errorMessage = $state('');
	let saved = $state(false);

	function applyConfig(c: FastEvolveConfig) {
		host = c.host ?? defaults.host;
		sshHost = c.ssh_host ?? defaults.ssh_host;
		sshPort = c.ssh_port ?? defaults.ssh_port;
		sshUser = c.ssh_user ?? defaults.ssh_user;
		checkoutPath = c.checkout_path ?? defaults.checkout_path;
		venvPath = c.venv_path ?? defaults.venv_path;
		workspaceRoot = c.workspace_root ?? '';
		codingAgent = c.coding_agent ?? '';
		initExplorerModel = c.init_explorer_model ?? '';
		taskExecutorModel = c.task_executor_model ?? '';
		metaGuidanceModel = c.meta_guidance_model ?? '';
		dashboardHost = c.dashboard_host ?? defaults.dashboard_host;
		dashboardPort = c.dashboard_port ?? defaults.dashboard_port;
		maxTotalTasks = c.max_total_tasks ?? defaults.max_total_tasks;
		maxTimeSeconds = c.max_time_seconds != null ? String(c.max_time_seconds) : '';
		lineageRootNumber = c.lineage_root_number ?? defaults.lineage_root_number;
		maxConcurrentTasks = c.max_concurrent_tasks ?? defaults.max_concurrent_tasks;
		pExploit = c.p_exploit ?? defaults.p_exploit;
		inspirationSampleNum = c.inspiration_sample_num ?? defaults.inspiration_sample_num;
		plateauWindow = c.plateau_window ?? defaults.plateau_window;
		plateauPatience = c.plateau_patience ?? defaults.plateau_patience;
		metaEvolveEnabled = c.meta_evolve_enabled ?? defaults.meta_evolve_enabled;
		guidanceNumToGenerate = c.guidance_num_to_generate ?? defaults.guidance_num_to_generate;
		guidanceMaxUses = c.guidance_max_uses ?? defaults.guidance_max_uses;
		notesEnabled = c.notes_enabled ?? defaults.notes_enabled;
		warmupTasks = c.warmup_tasks ?? defaults.warmup_tasks;
		updatedAt = c.updated_at ?? '';
	}

	function resetDefaults() {
		applyConfig({ ...defaults });
		saved = false;
		errorMessage = '';
	}

	async function load() {
		loading = true;
		errorMessage = '';
		try {
			const [cfgRes, modelsRes] = await Promise.all([
				fetch('/api/v1/admin/fast-evolve/config'),
				fetch('/api/v1/llm/models-toml')
			]);
			if (!cfgRes.ok) {
				const body = await cfgRes.json().catch(() => null);
				throw new Error(body?.message || m.fe_cfg_error_load());
			}
			if (modelsRes.ok) {
				const mBody = await modelsRes.json().catch(() => null);
				const list = Array.isArray(mBody?.models) ? (mBody.models as ModelOption[]) : [];
				llmModels = list.filter((entry) => entry.model_type === 'llm');
			}
			const c: FastEvolveConfig = await cfgRes.json();
			applyConfig(c);
			loaded = true;
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : m.fe_cfg_error_load();
		} finally {
			loading = false;
		}
	}

	function modelOptionsFor(current: string): ModelOption[] {
		if (!current || llmModels.some((entry) => entry.key === current)) {
			return llmModels;
		}
		return [{ key: current, model_type: 'llm', model_name: current }, ...llmModels];
	}

	async function save() {
		saving = true;
		errorMessage = '';
		saved = false;
		try {
			const trimmedTime = maxTimeSeconds.trim();
			const parsedTime = trimmedTime === '' ? null : Number(trimmedTime);
			if (parsedTime !== null && (!Number.isFinite(parsedTime) || parsedTime <= 0)) {
				throw new Error(m.fe_cfg_error_max_time());
			}
			const payload: FastEvolveConfig = {
				scope: 'default',
				host,
				ssh_host: sshHost,
				ssh_port: Number(sshPort),
				ssh_user: sshUser,
				checkout_path: checkoutPath,
				venv_path: venvPath,
				workspace_root: workspaceRoot,
				coding_agent: codingAgent,
				init_explorer_model: initExplorerModel,
				task_executor_model: taskExecutorModel,
				meta_guidance_model: metaGuidanceModel,
				dashboard_host: dashboardHost,
				dashboard_port: Number(dashboardPort),
				max_total_tasks: Number(maxTotalTasks),
				max_time_seconds: parsedTime,
				lineage_root_number: Number(lineageRootNumber),
				max_concurrent_tasks: Number(maxConcurrentTasks),
				p_exploit: Number(pExploit),
				inspiration_sample_num: Number(inspirationSampleNum),
				plateau_window: Number(plateauWindow),
				plateau_patience: Number(plateauPatience),
				meta_evolve_enabled: metaEvolveEnabled,
				guidance_num_to_generate: Number(guidanceNumToGenerate),
				guidance_max_uses: Number(guidanceMaxUses),
				notes_enabled: notesEnabled,
				warmup_tasks: Number(warmupTasks)
			};
			const r = await fetch('/api/v1/admin/fast-evolve/config', {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			});
			if (!r.ok) {
				const body = await r.json().catch(() => null);
				throw new Error(body?.message || m.fe_cfg_error_save());
			}
			const savedCfg: FastEvolveConfig = await r.json();
			applyConfig(savedCfg);
			saved = true;
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : m.fe_cfg_error_save();
		} finally {
			saving = false;
		}
	}

	onMount(load);
</script>

<section class:light={!darkMode} class="settings select-text">
	<div class="inner">
		<p class="eyebrow">{m.fe_cfg_eyebrow()}</p>
		<h1>{m.fe_cfg_title()}</h1>
		<p class="intro">{m.fe_cfg_intro()}</p>

		{#if updatedAt}
			<p class="meta">{m.fe_cfg_last_updated({ timestamp: updatedAt })}</p>
		{/if}

		{#if loading}
			<p>{m.fe_cfg_loading()}</p>
		{:else if errorMessage && !loaded}
			<p class="notice" role="alert">{errorMessage}</p>
			<button type="button" onclick={load}>{m.fe_cfg_retry()}</button>
		{:else}
			<form
				onsubmit={(e) => {
					e.preventDefault();
					save();
				}}
			>
				<h2>{m.fe_cfg_section_service()}</h2>
				<p class="help">{m.fe_cfg_section_service_help()}</p>
				<div class="grid">
					<label>
						{m.fe_cfg_host()}
						<input type="text" required bind:value={host} />
					</label>
					<label>
						{m.fe_cfg_ssh_host()}
						<input type="text" required bind:value={sshHost} />
					</label>
					<label>
						{m.fe_cfg_ssh_port()}
						<input type="number" min="1" max="65535" required bind:value={sshPort} />
					</label>
					<label>
						{m.fe_cfg_ssh_user()}
						<input type="text" required bind:value={sshUser} />
					</label>
					<label>
						{m.fe_cfg_coding_agent()}
						<select bind:value={codingAgent}>
							<option value="">{m.fe_cfg_model_placeholder()}</option>
							{#each modelOptionsFor(codingAgent) as opt (opt.key)}
								<option value={opt.key}>
									{opt.model_name ? `${opt.key} (${opt.model_name})` : opt.key}
								</option>
							{/each}
						</select>
					</label>
					<label>
						{m.fe_cfg_dashboard_host()}
						<input type="text" required bind:value={dashboardHost} />
					</label>
					<label>
						{m.fe_cfg_dashboard_port()}
						<input type="number" min="1" max="65535" required bind:value={dashboardPort} />
					</label>
				</div>

				<div class="grid-wide">
					<label>
						{m.fe_cfg_checkout_path()}
						<input type="text" required bind:value={checkoutPath} />
					</label>
					<label>
						{m.fe_cfg_venv_path()}
						<input type="text" required bind:value={venvPath} />
					</label>
					<label>
						{m.fe_cfg_workspace_root()}
						<input
							type="text"
							bind:value={workspaceRoot}
							placeholder={m.fe_cfg_workspace_root_placeholder()}
						/>
					</label>
				</div>

				<h2>{m.fe_cfg_section_models()}</h2>
				<p class="help">{m.fe_cfg_section_models_help()}</p>
				<div class="grid">
					<label>
						{m.fe_cfg_init_explorer_model()}
						<select bind:value={initExplorerModel}>
							<option value="">{m.fe_cfg_model_placeholder()}</option>
							{#each modelOptionsFor(initExplorerModel) as opt (opt.key)}
								<option value={opt.key}>
									{opt.model_name ? `${opt.key} (${opt.model_name})` : opt.key}
								</option>
							{/each}
						</select>
					</label>
					<label>
						{m.fe_cfg_task_executor_model()}
						<select bind:value={taskExecutorModel}>
							<option value="">{m.fe_cfg_model_placeholder()}</option>
							{#each modelOptionsFor(taskExecutorModel) as opt (opt.key)}
								<option value={opt.key}>
									{opt.model_name ? `${opt.key} (${opt.model_name})` : opt.key}
								</option>
							{/each}
						</select>
					</label>
					<label>
						{m.fe_cfg_meta_guidance_model()}
						<select bind:value={metaGuidanceModel}>
							<option value="">{m.fe_cfg_model_placeholder()}</option>
							{#each modelOptionsFor(metaGuidanceModel) as opt (opt.key)}
								<option value={opt.key}>
									{opt.model_name ? `${opt.key} (${opt.model_name})` : opt.key}
								</option>
							{/each}
						</select>
					</label>
				</div>

				<h2>{m.fe_cfg_section_run()}</h2>
				<p class="help">{m.fe_cfg_section_run_help()}</p>
				<div class="grid">
					<label>
						{m.fe_cfg_max_total_tasks()}
						<input type="number" min="1" max="10000" required bind:value={maxTotalTasks} />
					</label>
					<label>
						{m.fe_cfg_max_time_seconds()}
						<input
							type="number"
							min="1"
							step="any"
							bind:value={maxTimeSeconds}
							placeholder={m.fe_cfg_optional_unlimited()}
						/>
					</label>
					<label>
						{m.fe_cfg_lineage_root_number()}
						<input type="number" min="1" max="64" required bind:value={lineageRootNumber} />
					</label>
					<label>
						{m.fe_cfg_max_concurrent_tasks()}
						<input type="number" min="1" max="64" required bind:value={maxConcurrentTasks} />
					</label>
					<label>
						{m.fe_cfg_p_exploit()}
						<input type="number" min="0" max="1" step="0.05" required bind:value={pExploit} />
					</label>
					<label>
						{m.fe_cfg_inspiration_sample_num()}
						<input type="number" min="1" max="20" required bind:value={inspirationSampleNum} />
					</label>
					<label>
						{m.fe_cfg_plateau_window()}
						<input type="number" min="1" max="50" required bind:value={plateauWindow} />
					</label>
					<label>
						{m.fe_cfg_plateau_patience()}
						<input type="number" min="1" max="50" required bind:value={plateauPatience} />
					</label>
				</div>

				<h2>{m.fe_cfg_section_guidance()}</h2>
				<p class="help">{m.fe_cfg_section_guidance_help()}</p>
				<div class="grid">
					<label class="toggle">
						<input type="checkbox" bind:checked={metaEvolveEnabled} />
						<span>{m.fe_cfg_meta_evolve_enabled()}</span>
					</label>
					<label>
						{m.fe_cfg_guidance_num_to_generate()}
						<input
							type="number"
							min="1"
							max="20"
							required
							bind:value={guidanceNumToGenerate}
							disabled={!metaEvolveEnabled}
						/>
					</label>
					<label>
						{m.fe_cfg_guidance_max_uses()}
						<input
							type="number"
							min="1"
							max="20"
							required
							bind:value={guidanceMaxUses}
							disabled={!metaEvolveEnabled}
						/>
					</label>
					<label class="toggle">
						<input type="checkbox" bind:checked={notesEnabled} />
						<span>{m.fe_cfg_notes_enabled()}</span>
					</label>
					<label>
						{m.fe_cfg_warmup_tasks()}
						<input
							type="number"
							min="0"
							max="1000"
							required
							bind:value={warmupTasks}
							disabled={!notesEnabled}
						/>
					</label>
				</div>

				{#if errorMessage}
					<p class="notice" role="alert">{errorMessage}</p>
				{/if}
				{#if saved}
					<p class="success" role="status">{m.fe_cfg_saved()}</p>
				{/if}

				<div class="actions">
					<button type="submit" disabled={saving}>
						{saving ? m.fe_cfg_saving() : m.fe_cfg_save()}
					</button>
					<button type="button" class="secondary" onclick={resetDefaults} disabled={saving}>
						{m.fe_cfg_reset_defaults()}
					</button>
				</div>
			</form>
		{/if}
	</div>
</section>

<style>
	.settings {
		--bg: #171b26;
		--card: #1f2531;
		--ink: #e7edf2;
		--muted: #a1afbd;
		--line: #394657;
		--accent: #3b82f6;
		--btn-bg: #2563eb;
		--btn-bg-hover: #1d4ed8;
		--btn-ink: #ffffff;
		min-height: 100%;
		background: var(--bg);
		color: var(--ink);
		padding: clamp(24px, 4vw, 56px);
	}
	.settings.light {
		--bg: #f4f5f2;
		--card: #fff;
		--ink: #182b31;
		--muted: #566a70;
		--line: #cbd6d2;
		--accent: #1d4ed8;
		--btn-bg: #2563eb;
		--btn-bg-hover: #1d4ed8;
		--btn-ink: #ffffff;
	}
	.inner {
		max-width: 1000px;
		margin: auto;
	}
	.eyebrow {
		color: var(--accent);
		text-transform: uppercase;
		letter-spacing: 0.15em;
		font-size: 0.72rem;
		font-weight: 700;
	}
	h1 {
		font-size: clamp(1.8rem, 3.5vw, 2.6rem);
		letter-spacing: -0.03em;
		margin: 0.5rem 0;
	}
	h2 {
		font-size: 1.1rem;
		margin: 2rem 0 0.5rem;
	}
	.intro,
	.help,
	.meta {
		color: var(--muted);
		line-height: 1.55;
	}
	.help,
	.meta {
		font-size: 0.85rem;
		margin-bottom: 1rem;
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 1rem;
		margin-bottom: 1rem;
	}
	.grid-wide {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 1rem;
	}
	label {
		display: grid;
		gap: 0.45rem;
		font-size: 0.85rem;
		font-weight: 600;
	}
	label.toggle {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		padding-top: 1.4rem;
	}
	label.toggle input {
		width: auto;
	}
	input,
	select {
		width: 100%;
		border: 1px solid var(--line);
		background: var(--card);
		color: var(--ink);
		border-radius: 6px;
		padding: 0.65rem 0.75rem;
		font-size: 0.9rem;
	}
	input:disabled {
		opacity: 0.55;
	}
	.actions {
		display: flex;
		gap: 0.8rem;
		margin-top: 1.5rem;
	}
	button {
		border: 0;
		border-radius: 6px;
		background: var(--btn-bg);
		color: var(--btn-ink);
		font-weight: 600;
		padding: 0.8rem 1.35rem;
		cursor: pointer;
		transition: background-color 0.15s ease;
	}
	button:hover:not(:disabled) {
		background: var(--btn-bg-hover);
	}
	button.secondary {
		background: var(--card);
		color: var(--ink);
		border: 1px solid var(--line);
	}
	button.secondary:hover:not(:disabled) {
		background: var(--bg);
	}
	button:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.notice {
		color: #e6a66b;
		margin-top: 1rem;
	}
	.success {
		color: #16a34a;
		margin-top: 1rem;
	}
	@media (max-width: 720px) {
		.grid,
		.grid-wide {
			grid-template-columns: 1fr;
		}
	}
</style>
