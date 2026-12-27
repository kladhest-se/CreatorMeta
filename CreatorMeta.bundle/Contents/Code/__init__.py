# coding: utf-8
"""Independent legacy Plex TV agent."""
from __future__ import unicode_literals
import hashlib
import json
import re

NAME = 'CreatorMeta Agent'
LANGS = [Locale.Language.English, 'sv', 'de', 'fr', 'es', 'it', 'no', 'da', 'fi']
def Start():
    Log.Debug('CreatorMeta legacy agent initialized')


def pref(key):
    return (Prefs[key] or '').strip()


def clean(value):
    return re.sub(r'\s+', ' ', re.sub(r'<[^>]+>', ' ', value or '')).strip()


def norm(value):
    return re.sub(r'[\W_]+', ' ', clean(value).lower(), flags=re.UNICODE).strip()


def domain(url):
    m = re.match(r'^https://([a-z0-9.-]+)/[^\s\\]*$', url or '', re.I)
    return m.group(1).lower() if m else ''


def fetch(url, headers=None, limit=12582912):
    try:
        # Never pass directory credentials to a redirect target.
        data = HTTP.Request(url, headers=headers or {}, timeout=6, immediate=True,
                            follow_redirects=False, cacheTime=0 if headers else 3600).content
        if data and len(data) <= limit:
            return data
    except Exception:
        Log.Warn('CreatorMeta request failed for %s', domain(url))
    return None




# Legacy TV scanner integration. Only public IDs ever leave the server.
VIDEO_ID = re.compile(r'^[A-Za-z0-9_-]{11}$')
CHANNEL_ID = re.compile(r'^UC[A-Za-z0-9_-]{22}$')
PLAYLIST_ID = re.compile(r'^(?:PL|UU|OLAK5uy_|FL|RD)[A-Za-z0-9_-]{10,100}$')
BRACKET = re.compile(r'\[([a-zA-Z0-9_-]+)\]')


def tv_name(media):
    return clean(getattr(media, 'show', None) or getattr(media, 'title', None) or '')


def tv_files(media):
    entries = []
    seasons = getattr(media, 'seasons', {}) or {}
    for season in seasons:
        episodes = seasons[season].episodes
        for number in episodes:
            episode = episodes[number]
            for item in getattr(episode, 'items', []) or []:
                for part in getattr(item, 'parts', []) or []:
                    path = getattr(part, 'file', '') or ''
                    if path:
                        entries.append((season, number, path.replace('\\', '/')))
    return entries


def tv_identity(media):
    title = tv_name(media)
    source = ''
    videos = {}
    for value in BRACKET.findall(title):
        if CHANNEL_ID.match(value) or PLAYLIST_ID.match(value):
            source = value
    for season, number, path in tv_files(media):
        for value in BRACKET.findall(path):
            if PLAYLIST_ID.match(value) or (not source and CHANNEL_ID.match(value)):
                source = value
        for value in BRACKET.findall(path.split('/')[-1]):
            if VIDEO_ID.match(value):
                videos[(season, number)] = value
    if source:
        title = title.replace('[' + source + ']', '').strip()
    return title, source, videos


def yt_json(url, headers=None):
    try:
        return json.loads(fetch(url, headers) or '{}')
    except ValueError:
        return {}


def yt_items(endpoint, ids):
    key = pref('youtube_key')
    if not key:
        return {}
    # Values are validated by the scanner before this call.
    result = yt_json('https://www.googleapis.com/youtube/v3/' + endpoint +
                     '?part=snippet&maxResults=50&id=' + ','.join(ids),
                     {'X-Goog-Api-Key':key})
    snippets = {}
    for row in result.get('items', []):
        if row.get('id') in ids and row.get('snippet'):
            snippets[row['id']] = row['snippet']
    return snippets


def yt_feed(source):
    if CHANNEL_ID.match(source):
        param = 'channel_id='
    elif PLAYLIST_ID.match(source):
        param = 'playlist_id='
    else:
        return {}, {}
    raw = fetch('https://www.youtube.com/feeds/videos.xml?' + param + source)
    if not raw or b'<!DOCTYPE' in raw.upper() or b'<!ENTITY' in raw.upper() or b'\x00' in raw:
        return {}, {}
    atom = '{http://www.w3.org/2005/Atom}'
    yt = '{http://www.youtube.com/xml/schemas/2015}'
    mrss = '{http://search.yahoo.com/mrss/}'
    try:
        root = XML.ElementFromString(raw)
        show = dict(title=root.findtext(atom + 'title'),
                    channelTitle=root.findtext(atom + 'author/' + atom + 'name'))
        rows = {}
        for entry in root.findall(atom + 'entry'):
            vid = entry.findtext(yt + 'videoId')
            if VIDEO_ID.match(vid or ''):
                rows[vid] = dict(title=entry.findtext(atom + 'title'),
                                 publishedAt=entry.findtext(atom + 'published'),
                                 description=entry.findtext(mrss + 'group/' + mrss + 'description'))
        return show, rows
    except Exception:
        return {}, {}


def yt_image(snippet, dest):
    for size in ['maxres', 'high', 'medium', 'default']:
        url = (snippet.get('thumbnails') or {}).get(size, {}).get('url') or ''
        if not domain(url).endswith(('.ytimg.com', '.ggpht.com', '.googleusercontent.com')):
            continue
        if url in dest:
            return
        data = fetch(url, limit=8388608)
        if data and data.startswith((b'\xff\xd8', b'\x89PNG', b'RIFF')):
            dest[url] = Proxy.Media(data, sort_order=1)
            return


def tv_episode(target, row, vid):
    if row.get('title'):
        target.title = row['title']
    if row.get('description'):
        target.summary = row['description']
    if row.get('publishedAt'):
        try:
            target.originally_available_at = Datetime.ParseDate(row['publishedAt']).date()
        except Exception:
            pass
    if hasattr(target, 'thumbs'):
        if not row.get('thumbnails') and vid:
            row['thumbnails'] = {'high':{'url':'https://i.ytimg.com/vi/' + vid + '/hqdefault.jpg'}}
        yt_image(row, target.thumbs)


def tv_update(metadata, media):
    title, source, videos = tv_identity(media)
    if CHANNEL_ID.match(metadata.id) or PLAYLIST_ID.match(metadata.id):
        source = metadata.id
    show, rows = {}, {}
    ids = sorted(set(videos.values()))
    if pref('youtube_key'):
        for i in range(0, len(ids), 50):
            rows.update(yt_items('videos', ids[i:i+50]))
        if not source and rows:
            channel = next(iter(rows.values())).get('channelId') or ''
            if CHANNEL_ID.match(channel):
                source = channel
        if source:
            kind = 'channels' if CHANNEL_ID.match(source) else 'playlists'
            show = yt_items(kind, [source]).get(source, {})
    if source and (not show or len(rows) < len(ids)):
        feed, recent = yt_feed(source)
        show = show or feed
        for vid in recent:
            if vid not in rows:
                rows[vid] = recent[vid]
    metadata.title = show.get('title') or title or metadata.title
    if show.get('description'):
        metadata.summary = show['description']
    if show.get('channelTitle'):
        metadata.studio = show['channelTitle']
    if hasattr(metadata, 'posters'):
        yt_image(show, metadata.posters)
    for position, vid in videos.items():
        row = rows.get(vid)
        if not row:
            row = yt_json('https://www.youtube.com/oembed?format=json&url=https%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3D' + vid)
            if not row.get('title'):
                continue
        season, number = position
        tv_episode(metadata.seasons[season].episodes[number], row, vid)


class CreatorMetaVideo(Agent.TV_Shows):
    name = NAME
    languages = LANGS
    primary_provider = True
    accepts_from = ['com.plexapp.agents.localmedia']

    def search(self, results, media, lang, manual=False, **kwargs):
        title, source, videos = tv_identity(media)
        if not source and not videos:
            return
        if not source:
            if not title:
                return
            source = 'local' + hashlib.sha256(norm(title).encode('utf-8')).hexdigest()[:32]
        results.Append(MetadataSearchResult(id=source, name=title or source, score=100, lang=lang))

    def update(self, metadata, media, lang, force=False, **kwargs):
        tv_update(metadata, media)
