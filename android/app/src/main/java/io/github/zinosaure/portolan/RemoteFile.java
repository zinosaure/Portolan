package io.github.zinosaure.portolan;

import android.content.Intent;
import android.net.Uri;
import android.webkit.MimeTypeMap;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.Locale;
import java.util.Set;

/** A file or folder on a server. */
record RemoteFile(String server, String root, String dir, String name, boolean folder, long size, long modified, boolean partial, boolean locked) {
    // Android's own table knows few of these.
    private static final Set<String> VIDEO = Set.of("mp4", "m4v", "mkv", "webm", "avi", "mov", "ts", "m2ts", "mpg", "mpeg", "wmv", "flv", "3gp", "vob");
    private static final Set<String> AUDIO = Set.of("mp3", "m4a", "aac", "flac", "ogg", "opus", "wav", "wma", "ac3", "dts", "ape", "aiff");
    private static final Set<String> IMAGE = Set.of("jpg", "jpeg", "png", "gif", "webp", "bmp", "heic", "heif", "avif");
    private static final Set<String> TEXT = Set.of("txt", "md", "log", "nfo", "srt", "vtt", "csv", "json", "xml", "yml", "yaml", "ini", "conf", "sh",
            "py", "js", "java", "go", "c", "h", "css", "m3u", "cue");

    private static final Set<String> ARCHIVE = Set.of("zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "tbz2", "xz", "txz", "zst", "iso", "cbz", "cbr");

    /** Begins the place of a cloud, as "@name/" that of a friend: see server/clouds.go. */
    static final String CLOUD = "@/";

    enum Kind {FOLDER, VIDEO, AUDIO, IMAGE, TEXT, OTHER}

    int icon() {
        return switch (kind()) {
            case FOLDER -> locked ? R.drawable.lock : R.drawable.folder;
            case VIDEO -> R.drawable.video;
            case AUDIO -> R.drawable.music;
            case IMAGE -> R.drawable.image;
            case TEXT -> R.drawable.file;
            case OTHER -> archive() ? R.drawable.archive : R.drawable.file;
        };
    }

    /** From the place it is in. */
    String path() {
        return dir.isEmpty() ? name : name.isEmpty() ? dir : dir + "/" + name;
    }

    /** What to call it: a place itself has no name of its own. */
    String label() {
        return name.isEmpty() ? called(root) : name;
    }

    /** At a friend's or in a cloud, which our server asks. */
    boolean away() {
        return root.startsWith("@");
    }

    boolean inCloud() {
        return root.startsWith(CLOUD);
    }

    /** What to call a place. */
    static String called(String root) {
        return root.startsWith(CLOUD) ? root.substring(CLOUD.length()) : root;
    }

    /** This folder, to go in. */
    Server.Folder inside() {
        return new Server.Folder(server, root, path());
    }

    boolean archive() {
        return kind() == Kind.OTHER && ARCHIVE.contains(extension()) || name.matches("(?i).*\\.(7z|zip)\\.\\d+");
    }

    /** Something that can become an application of the server. */
    boolean program() {
        return !folder && Set.of("appimage", "exe").contains(extension());
    }

    /** Without its extension. */
    String stem() {
        int dot = name.lastIndexOf('.');

        return dot > 0 ? name.substring(0, dot) : name;
    }

    static RemoteFile of(Server.Folder at, JSONObject json) {
        // Search results say where they are.
        String where = json.has("dir") ? json.optString("dir") : at.dir();

        return new RemoteFile(at.server(), at.root(), where, json.optString("name"), json.optBoolean("folder"), json.optLong("size"),
                java.time.OffsetDateTime.parse(json.optString("modified")).toInstant().toEpochMilli(), json.optBoolean("partial"), json.optBoolean("locked"));
    }

    String extension() {
        int dot = name.lastIndexOf('.');

        return dot < 0 ? "" : name.substring(dot + 1).toLowerCase(Locale.ROOT);
    }

    Kind kind() {
        if (folder) {
            return Kind.FOLDER;
        }
        String extension = extension();

        if (VIDEO.contains(extension)) {
            return Kind.VIDEO;
        }

        if (AUDIO.contains(extension)) {
            return Kind.AUDIO;
        }

        if (IMAGE.contains(extension)) {
            return Kind.IMAGE;
        }

        return TEXT.contains(extension) ? Kind.TEXT : Kind.OTHER;
    }

    String type() {
        return type(name);
    }

    static String type(String name) {
        String known = MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(name.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT));

        return known == null ? "application/octet-stream" : known;
    }

    /** To remember it on this phone, with its server. */
    static RemoteFile kept(JSONObject one) throws JSONException {
        return new RemoteFile(one.getString("server"), one.getString("root"), one.getString("dir"), one.getString("name"), one.optBoolean("folder"),
                one.optLong("size"), one.optLong("modified"), false, false);
    }

    JSONObject keep() throws JSONException {
        return json().put("server", server).put("folder", folder).put("size", size).put("modified", modified);
    }

    /** Names this file in a request, among other arguments. */
    JSONObject json() {
        try {
            return new JSONObject().put("root", root).put("dir", dir).put("name", name);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    RemoteFile sibling(String other) {
        return new RemoteFile(server, root, dir, other, false, 0, 0, false, false);
    }

    Uri uri() {
        return new Uri.Builder().scheme("portolan").authority("file").appendPath(name)
                .appendQueryParameter("server", server).appendQueryParameter("root", root).appendQueryParameter("dir", dir).build();
    }

    static RemoteFile of(Uri uri) {
        return new RemoteFile(uri.getQueryParameter("server"), uri.getQueryParameter("root"), uri.getQueryParameter("dir"), uri.getLastPathSegment(), false, 0, 0, false, false);
    }

    Intent into(Intent intent) {
        return intent.putExtra("server", server).putExtra("root", root).putExtra("dir", dir).putExtra("name", name).putExtra("size", size).putExtra("modified", modified);
    }

    static RemoteFile from(Intent intent) {
        return new RemoteFile(intent.getStringExtra("server"), intent.getStringExtra("root"), intent.getStringExtra("dir"), intent.getStringExtra("name"), false,
                intent.getLongExtra("size", 0), intent.getLongExtra("modified", 0), false, false);
    }
}
