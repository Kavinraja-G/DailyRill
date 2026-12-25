import { api, type Imported } from './api';
import { library } from './library.svelte';
import { signIn } from './session.svelte';
import { plural } from './text';

/** Imports a file. This lives outside of Settings, so that it goes on when they are closed. */
class Importer {
	step = $state<'' | 'uploading' | 'importing'>('');
	percent = $state(0);
	result = $state('');
	/** What could not be taken over. */
	notes = $state<string[]>([]);
	error = $state('');

	/** Takes an export from DailyRill (a zip) or FreshRSS (an SQLite file), or an OPML file. */
	async start(file: File) {
		this.result = this.error = '';
		this.notes = [];
		[this.step, this.percent] = ['uploading', 0];
		try {
			if (/^(PK|SQLite)/.test(await file.slice(0, 6).text())) {
				const added = await api.importData(file, (step, percent) => ([this.step, this.percent] = [step, percent]));
				this.result = describe(added);
				this.notes = added.notes;
				signIn(await api.me()); // for the settings
			} else {
				const { added, skipped } = await api.importOPML(file);
				this.result = `Added ${plural(added, 'feed')}.` + (skipped ? ` Skipped ${skipped} that you already follow or that cannot be used.` : '');
			}
		} catch (e) {
			this.error = (e as Error).message;
		}
		this.step = '';
		await library.load().catch(() => {}); // the next event brings another chance
	}
}
export const importer = new Importer();

function describe(l: Imported): string {
	const said: string[] = [];
	if (l.feeds_added || l.articles_added) said.push(`Added ${plural(l.feeds_added, 'feed')} and ${plural(l.articles_added, 'article')}.`);
	if (l.articles_updated) said.push(`Marked ${plural(l.articles_updated, 'article')} read or starred, as in the file.`);
	if (!said.length) said.push('Everything in this file was already here.');
	if (l.skipped) said.push(`${plural(l.skipped, 'entry', 'entries')} could not be used.`);
	return said.join(' ');
}
