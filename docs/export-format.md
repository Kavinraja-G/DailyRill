# The export file

**Settings > Import & export** gives each person one file with everything they have in DailyRill. Any DailyRill can import it, whichever database it uses. The format is simple on purpose, so that other programs can read and write it too.

The file is a zip with three text files (UTF-8):

| File | Content |
|---|---|
| `dailyrill.json` | What this is, plus settings and folders |
| `feeds.jsonl` | One feed per line, as JSON |
| `articles.jsonl` | One article per line, as JSON |

## dailyrill.json

```json
{
  "format": "dailyrill",
  "version": 1,
  "created_at": "2026-12-25T10:00:00Z",
  "program": "0.1.0",
  "settings": { "theme": "light", "text_size": 1.25 },
  "folders": [["News"], ["News", "Technology"]]
}
```

- `format` and `version` are required. DailyRill refuses a `version` that is newer than it knows. New optional fields do not change the version, so ignore fields you do not know.
- `settings` has only what the person changed. The names are those of `Settings` in [`openapi.yaml`](../api/openapi.yaml). `remove_after_months` is left out: importing a file must never start removing articles.
- `folders` lists each folder by its path from the top.

## feeds.jsonl

```json
{"url":"https://example.com/feed.xml","site_url":"https://example.com/","title":"Example","custom_title":"My example","folder":["News","Technology"]}
```

Only `url` is required. It may have up to 2,000 characters. `title` is the feed's own, `custom_title` the one the person gave it. Without `folder`, the feed is at the top level.

## articles.jsonl

```json
{"feed":"https://example.com/feed.xml","guid":"https://example.com/1","url":"https://example.com/1","title":"Hello","author":"Ann","image_url":"https://example.com/1.png","published_at":"2026-12-24T08:00:00Z","read":true,"read_at":"2026-12-25T09:00:00Z","starred":true,"html":"<p>Hello</p>"}
{"feed":"https://example.com/feed.xml","guid":"https://example.com/0","removed":true}
```

- `feed` is the `url` of a line in `feeds.jsonl`, and `guid` the article's id in that feed. Both are required.
- `removed` marks an article that was read and then cleaned up. Feeds often go on listing such articles, and this keeps them from coming back as new.
- Articles are sorted by date, oldest first.
- A line may have up to 4 MB. Longer ones are skipped when importing.

## What importing does

- It only adds. Feeds match by address and articles by `guid`. What is already there keeps its folder, title and text.
- An article that is read or starred on either side stays so.
- Settings are taken over only where the person has not chosen something else.
- Importing a file twice changes nothing. If it was interrupted, import the file again and it does the rest.
- The file is treated like a feed from an unknown website: HTML is sanitised, and only web links are kept.

**Feed addresses can contain access keys,** for example those of paid newsletters. Treat the file as private.
