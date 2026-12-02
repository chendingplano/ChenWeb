<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';

	// orientationSrc: optional URL returning { status, rotation } where rotation is the clockwise
	// angle (0/90/180/270) that makes the image upright. It is applied as the initial rotation.
	let { src, alt = '', orientationSrc = '' }: { src: string; alt?: string; orientationSrc?: string } = $props();
	let rotation = $state(0);
	let zoom = $state(1);
	let width = $state(0);
	let height = $state(0);
	let viewportWidth = $state(0);
	let viewportHeight = $state(0);
	let rotated = $derived(rotation % 180 !== 0);
	let frameWidth = $derived(rotated ? height : width);
	let frameHeight = $derived(rotated ? width : height);
	let fit = $derived(frameWidth && frameHeight ? Math.min(1, Math.max(1, viewportWidth - 32) / frameWidth, Math.max(1, viewportHeight - 32) / frameHeight) : 1);
	let scale = $derived(fit * zoom);

	$effect(() => {
		src;
		rotation = 0;
		zoom = 1;
		width = 0;
		height = 0;
	});

	$effect(() => {
		const url = orientationSrc;
		if (!url) return;
		const controller = new AbortController();
		fetch(url, { signal: controller.signal, credentials: 'include' })
			.then((res) => (res.ok ? res.json() : null))
			.then((data) => {
				const deg = Number(data?.rotation);
				// A manual rotation made while detection ran wins over the detected angle.
				if (data?.status && [90, 180, 270].includes(deg) && rotation === 0) rotation = deg;
			})
			.catch(() => {
				// Detection is best-effort; the manual rotate buttons remain available.
			});
		return () => controller.abort();
	});
</script>

<div class="viewer">
	<div class="toolbar">
		<button type="button" onclick={() => zoom = Math.max(0.25, zoom / 1.25)} title={m.shared_pdf_viewer_zoom_out()} aria-label={m.shared_pdf_viewer_zoom_out()}>−</button>
		<span aria-live="polite">{Math.round(zoom * 100)}%</span>
		<button type="button" onclick={() => zoom = Math.min(8, zoom * 1.25)} title={m.shared_pdf_viewer_zoom_in()} aria-label={m.shared_pdf_viewer_zoom_in()}>+</button>
		<button type="button" onclick={() => rotation = (rotation + 270) % 360}>{m.markdown_files_rotate_left()}</button>
		<button type="button" onclick={() => rotation = (rotation + 90) % 360}>{m.markdown_files_rotate_right()}</button>
	</div>
	<div class="viewport" bind:clientWidth={viewportWidth} bind:clientHeight={viewportHeight}>
		<div class="canvas">
			<div class="frame" style:width={`${frameWidth * scale}px`} style:height={`${frameHeight * scale}px`}>
				<img {src} {alt} style:width={`${width * scale}px`} style:height={`${height * scale}px`} style:transform={`translate(-50%, -50%) rotate(${rotation}deg)`} onload={(event) => { width = event.currentTarget.naturalWidth; height = event.currentTarget.naturalHeight; }} />
			</div>
		</div>
	</div>
</div>

<style>
	.viewer { display: flex; flex-direction: column; min-height: 0; min-width: 0; width: 100%; height: 100%; background: #17191e; color: #f5f5f5; }
	.toolbar { display: flex; align-items: center; gap: 8px; padding: 8px 12px; background: #282b32; flex-wrap: wrap; }
	.toolbar button { color: inherit; background: #393d47; border: 1px solid #626875; border-radius: 6px; padding: 6px 12px; cursor: pointer; }
	.toolbar button:hover { background: #505663; }
	.toolbar button:focus-visible { outline: 2px solid #a8b6ff; outline-offset: 2px; }
	.toolbar span { min-width: 3.2em; text-align: center; }
	.viewport { flex: 1; min-height: 0; overflow: auto; }
	.canvas { min-width: 100%; min-height: 100%; width: max-content; height: max-content; display: flex; align-items: center; justify-content: center; padding: 16px; box-sizing: border-box; }
	.frame { position: relative; flex: none; }
	.frame img { position: absolute; left: 50%; top: 50%; max-width: none; }
</style>
