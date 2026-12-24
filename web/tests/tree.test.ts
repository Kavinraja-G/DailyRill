import { expect, test } from 'vitest';
import type { Feed, Folder } from '#lib/api.ts';
import { buildTree, folderOptions } from '#lib/tree.ts';

const folder = (id: number, parent_id: number | null = null): Folder => ({ id, parent_id, name: 'F' + id });
const feed = (id: number, folder_id: number | null, unread: number) => ({ id, folder_id, unread }) as Feed;

test('unread counts add up through nested folders', () => {
	const tree = buildTree([folder(1), folder(2, 1)], [feed(1, 2, 5), feed(2, 1, 3), feed(3, null, 1)]);
	expect(tree.unread).toBe(9);
	expect(tree.folders[0].unread).toBe(8);
	expect(tree.folders[0].folders[0].feeds.map((f) => f.id)).toEqual([1]);
});

test('a folder cannot be offered as its own parent, nor can its subfolders', () => {
	const options = folderOptions([folder(1), folder(2, 1), folder(3, 2), folder(4)], 2);
	expect(options.map((o) => o.id)).toEqual([1, 4]);
});
