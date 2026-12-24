import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';
import { accents, contrast, readable } from '#lib/accent.ts';

test('contrast matches the WCAG extremes', () => {
	expect(contrast('#000000', '#ffffff')).toBeCloseTo(21);
	expect(contrast('#777777', '#777777')).toBe(1);
});

// From the style sheet itself, so that changing the palette re-checks every accent.
const css = readFileSync('src/app.css', 'utf8');
const backgrounds = (theme: string) => {
	const block = css.slice(css.indexOf(theme + ' {'));
	return ['--chalk', '--bank'].map((name) => block.match(new RegExp(`${name}: (#[0-9a-f]{6})`))![1]);
};
const onDark = backgrounds("[data-theme='dark']");
const onLight = backgrounds("[data-theme='light']");

test('every color becomes readable in both themes', () => {
	const extremes = ['#000000', '#ffffff', '#ffff00', '#00ff00', '#0000ff', '#ff0000', '#808080'];
	for (const color of [...accents.map((a) => a.color), ...extremes]) {
		const { light, dark } = readable(color);
		for (const bg of onLight) expect(contrast(light, bg), `${color} on ${bg}`).toBeGreaterThanOrEqual(4.5);
		for (const bg of onDark) expect(contrast(dark, bg), `${color} on ${bg}`).toBeGreaterThanOrEqual(4.5);
	}
});

test('a color that is already readable is left alone', () => {
	expect(readable('#7447c7').light).toBe('#7447c7');
});
