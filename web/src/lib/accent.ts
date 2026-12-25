// The accent color marks unread articles, links, main buttons and whatever is
// selected. People pick one color; each theme gets a version of it that is
// readable on its backgrounds.
import { storage } from './platform';

export const DEFAULT_ACCENT = '#1c62c4';

/** Orange is missing on purpose: it means "starred". */
export const accents = [
	{ name: 'River', color: DEFAULT_ACCENT },
	{ name: 'Lagoon', color: '#0b7190' },
	{ name: 'Violet', color: '#7447c7' },
	{ name: 'Raspberry', color: '#b52a62' },
	{ name: 'Moss', color: '#3d7a35' },
	{ name: 'Slate', color: '#52647a' }
];

type RGB = [number, number, number];

const parse = (hex: string): RGB => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as RGB;
const format = (c: RGB) => '#' + c.map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');

function luminance(c: RGB): number {
	const [r, g, b] = c.map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** WCAG contrast ratio, from 1 to 21. */
export function contrast(a: string, b: string): number {
	const [hi, lo] = [luminance(parse(a)), luminance(parse(b))].sort((x, y) => y - x);
	return (hi + 0.05) / (lo + 0.05);
}

/** Changes only the lightness, so a color keeps its hue and stays vivid. */
function withLightness(c: RGB, l: number): string {
	const [hi, lo] = [Math.max(...c) / 255, Math.min(...c) / 255];
	const old = (hi + lo) / 2;
	const spread = (x: number) => 1 - Math.abs(2 * x - 1);
	const scale = spread(old) ? spread(l) / spread(old) : 0;
	return format(c.map((v) => 255 * Math.min(1, Math.max(0, l + (v / 255 - old) * scale))) as RGB);
}

function shift(color: string, step: number, background: string, ratio: number): string {
	const c = parse(color);
	let l = (Math.max(...c) + Math.min(...c)) / 510;
	let result = color;
	while (contrast(result, background) < ratio) result = withLightness(c, (l = Math.min(1, Math.max(0, l + step))));
	return result;
}

/** Versions for light and dark, measured against each theme's hardest background (see app.css). */
export const readable = (color: string) =>
	color === DEFAULT_ACCENT
		? { light: DEFAULT_ACCENT, dark: '#6cb2ff' }
		: { light: shift(color, -0.02, '#eeeff2', 4.5), dark: shift(color, 0.02, '#17181c', 6) };

export const isColor = (s: string) => /^#[0-9a-f]{6}$/i.test(s);

export const savedAccent = () => {
	const color = storage.get('accent')?.split(' ')[0] ?? '';
	return isColor(color) ? color : DEFAULT_ACCENT;
};

export function applyAccent(color: string) {
	const root = document.documentElement.style;
	if (color === DEFAULT_ACCENT) {
		storage.set('accent', '');
		root.removeProperty('--accent-light');
		root.removeProperty('--accent-dark');
		return;
	}
	const { light, dark } = readable(color);
	// All three, so that app.html can apply them before this code has loaded.
	storage.set('accent', `${color} ${light} ${dark}`);
	root.setProperty('--accent-light', light);
	root.setProperty('--accent-dark', dark);
}
