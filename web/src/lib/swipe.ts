import type { Attachment } from 'svelte/attachments';

/** How many pixels a finger has to move for a swipe to count. */
export const FAR = 70;
/** This much at both sides belongs to the phone, which goes back and forward there. */
const EDGE = 24;

/**
 * Follows a finger that moves sideways, or down from the top of what scrolls.
 * `onmove` gets the distance, and 0 once the finger is gone. `onswipe` is called
 * at the end if it went far enough. Everything has a button too, so nobody needs this.
 */
export function swipe(direction: 'sideways' | 'down', onmove: (by: number) => void, onswipe: (by: number) => void): Attachment<HTMLElement> {
	return (node) => {
		let state: 'off' | 'waiting' | 'on' = 'off';
		let [x, y, since, by] = [0, 0, 0, 0];

		function stop() {
			if (state === 'on') onmove(0);
			state = 'off';
		}
		function start(e: TouchEvent) {
			stop();
			const finger = e.touches[0];
			if (e.touches.length > 1 || finger.clientX < EDGE || finger.clientX > innerWidth - EDGE || taken(e.target as Element)) return;
			[x, y, since] = [finger.clientX, finger.clientY, e.timeStamp];
			state = 'waiting';
		}
		/** Wide tables scroll sideways themselves, and players have sliders. */
		function taken(el: Element | null) {
			if (direction === 'sideways' && el?.closest('audio, video, input')) return true;
			for (; el; el = el === node ? null : el.parentElement) {
				if (direction === 'down' ? el.scrollTop > 0 : el.scrollWidth > el.clientWidth && /auto|scroll/.test(getComputedStyle(el).overflowX)) return true;
			}
			return false;
		}
		function move(e: TouchEvent) {
			if (state === 'off') return;
			if (e.touches.length > 1) return stop();
			const [dx, dy] = [e.touches[0].clientX - x, e.touches[0].clientY - y];
			if (state === 'waiting') {
				if (Math.hypot(dx, dy) < 8) return;
				const [along, across] = direction === 'down' ? [dy, Math.abs(dx)] : [Math.abs(dx), Math.abs(dy)];
				// A finger that rested first is selecting text. Not cancelable means that the page scrolls already.
				const other = along < 1.5 * across || e.timeStamp - since > 400 || getSelection()?.type === 'Range' || !e.cancelable;
				state = other ? 'off' : 'on';
				if (other) return;
			}
			e.preventDefault();
			onmove((by = direction === 'down' ? Math.max(dy, 0) : dx));
		}
		function end() {
			const swiped = state === 'on' && Math.abs(by) >= FAR;
			stop();
			if (swiped) onswipe(by);
		}

		node.addEventListener('touchstart', start, { passive: true });
		node.addEventListener('touchmove', move, { passive: false });
		node.addEventListener('touchend', end);
		node.addEventListener('touchcancel', stop);
		return () => {
			stop();
			node.removeEventListener('touchstart', start);
			node.removeEventListener('touchmove', move);
			node.removeEventListener('touchend', end);
			node.removeEventListener('touchcancel', stop);
		};
	};
}
