// Everything that differs between a browser and a future desktop or phone app
// belongs here, so the rest of the code never touches those features directly.

export const storage = {
	get(key: string): string | null {
		try {
			return localStorage.getItem('dailyrill.' + key);
		} catch {
			return null; // storage can be blocked
		}
	},
	set(key: string, value: string) {
		try {
			localStorage.setItem('dailyrill.' + key, value);
		} catch {
			// The setting then lasts until the page closes.
		}
	}
};

/** Address of the DailyRill server. Empty means the site this page came from. */
export function serverURL(): string {
	return (storage.get('server') ?? '').replace(/\/+$/, '');
}

export function openLink(url: string) {
	window.open(url, '_blank', 'noopener,noreferrer');
}

/** Opens the system share sheet, or copies the link where there is none. */
export async function share(title: string, url: string): Promise<'shared' | 'copied' | 'failed'> {
	try {
		if (navigator.share) {
			await navigator.share({ title, url });
			return 'shared';
		}
		await navigator.clipboard.writeText(url);
		return 'copied';
	} catch (e) {
		return (e as Error).name === 'AbortError' ? 'shared' : 'failed';
	}
}

export function saveFile(name: string, content: Blob) {
	const a = document.createElement('a');
	a.href = URL.createObjectURL(content);
	a.download = name;
	a.click();
	setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
}
