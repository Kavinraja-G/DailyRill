const relative = new Intl.RelativeTimeFormat(undefined, { style: 'short', numeric: 'always' });

/** "5 min. ago" within a day, otherwise the date. */
export function shortTime(iso: string, now = Date.now()): string {
	const date = new Date(iso);
	const minutes = Math.round((now - date.getTime()) / 60_000);
	if (minutes < 60) return relative.format(-Math.max(minutes, 1), 'minute');
	if (minutes < 24 * 60) return relative.format(-Math.round(minutes / 60), 'hour');
	const sameYear = date.getFullYear() === new Date(now).getFullYear();
	return date.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: sameYear ? undefined : 'numeric' });
}

export const longTime = (iso: string) =>
	new Date(iso).toLocaleString(undefined, { dateStyle: 'long', timeStyle: 'short' });
