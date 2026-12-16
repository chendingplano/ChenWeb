export interface DialogRect {
	x: number;
	y: number;
	w?: number;
	h?: number;
}

export interface MovableDialogOptions {
	anchor?: DOMRect;
	initialRect?: DialogRect;
	onRectChange?: (rect: DialogRect) => void;
}

function isDOMRectLike(value: unknown): value is DOMRect {
	return Boolean(value && typeof value === 'object' && 'left' in value && 'top' in value && 'right' in value);
}

/** Move a native dialog by its title bar and keep its resize corner in view. */
export function movableDialog(header: HTMLElement, param?: DOMRect | MovableDialogOptions) {
	const dialog = header.closest('dialog');
	if (!dialog) return;
	const panel = dialog;
	const margin = 8;
	let drag: { id: number; x: number; y: number; moved: boolean } | undefined;

	function normalizeOpts(input?: DOMRect | MovableDialogOptions): MovableDialogOptions {
		if (!input) return {};
		if (isDOMRectLike(input)) return { anchor: input };
		return input;
	}

	let opts = normalizeOpts(param);
	let lastReported = '';

	function emitRect() {
		if (!opts.onRectChange || !panel.open) return;
		const rect = panel.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) return;
		const next: DialogRect = {
			x: Math.round(rect.left),
			y: Math.round(rect.top),
			w: Math.round(rect.width),
			h: Math.round(rect.height)
		};
		const key = `${next.x},${next.y},${next.w},${next.h}`;
		if (key === lastReported) return;
		lastReported = key;
		opts.onRectChange(next);
	}

	function position(x: number, y: number) {
		const { width, height } = panel.getBoundingClientRect();
		const left = Math.max(margin, Math.min(x, window.innerWidth - width - margin));
		const top = Math.max(margin, Math.min(y, window.innerHeight - height - margin));
		Object.assign(panel.style, {
			inset: `${top}px auto auto ${left}px`,
			margin: '0',
			maxWidth: `calc(100vw - ${left + margin}px)`,
			maxHeight: `calc(100dvh - ${top + margin}px)`
		});
	}

	function applyInitialPlacement() {
		if (!panel.open) return;
		const r = opts.initialRect;
		if (r && typeof r.x === 'number' && typeof r.y === 'number') {
			if (typeof r.w === 'number' && r.w > 120) {
				panel.style.width = `${Math.min(Math.round(r.w), window.innerWidth - margin * 2)}px`;
			}
			if (typeof r.h === 'number' && r.h > 100) {
				panel.style.height = `${Math.min(Math.round(r.h), window.innerHeight - margin * 2)}px`;
			}
			position(r.x, r.y);
			return;
		}
		if (!opts.anchor) return;
		const { width, height } = panel.getBoundingClientRect();
		const left = opts.anchor.right + margin + width <= window.innerWidth
			? opts.anchor.right + margin
			: opts.anchor.left - width - margin;
		if (left >= margin) {
			position(left, opts.anchor.top);
		} else {
			const below = opts.anchor.bottom + margin;
			position(
				opts.anchor.left,
				below + height <= window.innerHeight ? below : opts.anchor.top - height - margin
			);
		}
	}

	function start(event: PointerEvent) {
		if (event.button !== 0 || (event.target as Element).closest('button')) return;
		const rect = panel.getBoundingClientRect();
		position(rect.left, rect.top);
		drag = {
			id: event.pointerId,
			x: event.clientX - rect.left,
			y: event.clientY - rect.top,
			moved: false
		};
		header.setPointerCapture(event.pointerId);
	}

	function move(event: PointerEvent) {
		if (drag?.id !== event.pointerId) return;
		drag.moved = true;
		position(event.clientX - drag.x, event.clientY - drag.y);
	}

	function end(event: PointerEvent) {
		if (drag?.id !== event.pointerId) return;
		const moved = drag.moved;
		drag = undefined;
		if (moved) emitRect();
	}

	function fit() {
		if (!panel.style.top) return;
		panel.style.maxWidth = 'calc(100vw - 16px)';
		panel.style.maxHeight = 'calc(100dvh - 16px)';
		const rect = panel.getBoundingClientRect();
		position(rect.left, rect.top);
	}

	let resizeTimer: ReturnType<typeof setTimeout> | undefined;
	const resizeObserver =
		typeof ResizeObserver !== 'undefined'
			? new ResizeObserver(() => {
					if (!panel.open || drag) return;
					clearTimeout(resizeTimer);
					resizeTimer = setTimeout(emitRect, 220);
				})
			: null;
	resizeObserver?.observe(panel);

	// The native dialog must be open before its dimensions are available.
	const frame = requestAnimationFrame(applyInitialPlacement);
	header.addEventListener('pointerdown', start);
	header.addEventListener('pointermove', move);
	header.addEventListener('lostpointercapture', end);
	window.addEventListener('resize', fit);

	return {
		update(nextParam?: DOMRect | MovableDialogOptions) {
			opts = normalizeOpts(nextParam);
		},
		destroy() {
			cancelAnimationFrame(frame);
			clearTimeout(resizeTimer);
			resizeObserver?.disconnect();
			header.removeEventListener('pointerdown', start);
			header.removeEventListener('pointermove', move);
			header.removeEventListener('lostpointercapture', end);
			window.removeEventListener('resize', fit);
		}
	};
}
