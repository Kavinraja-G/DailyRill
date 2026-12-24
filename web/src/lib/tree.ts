import type { Feed, Folder } from './api';

export interface FolderNode {
	folder: Folder;
	folders: FolderNode[];
	feeds: Feed[];
	unread: number;
}

/** Nests folders and feeds, both already sorted by the server, and adds up unread counts. */
export function buildTree(folders: Folder[], feeds: Feed[]): { folders: FolderNode[]; feeds: Feed[]; unread: number } {
	const build = (parent: number | null): { folders: FolderNode[]; feeds: Feed[]; unread: number } => {
		const own = feeds.filter((f) => f.folder_id === parent);
		const nodes = folders
			.filter((f) => f.parent_id === parent)
			.map((folder) => ({ folder, ...build(folder.id) }));
		const sum = (list: { unread: number }[]) => list.reduce((n, x) => n + x.unread, 0);
		return { folders: nodes, feeds: own, unread: sum(own) + sum(nodes) };
	};
	return build(null);
}

/** Folders as a flat, indented list for select boxes, leaving out one branch. */
export function folderOptions(folders: Folder[], without?: number): { id: number; label: string }[] {
	const walk = (parent: number | null, depth: number): { id: number; label: string }[] =>
		folders
			.filter((f) => f.parent_id === parent && f.id !== without)
			.flatMap((f) => [{ id: f.id, label: '\u2003'.repeat(depth) + f.name }, ...walk(f.id, depth + 1)]);
	return walk(null, 0);
}
