package io.github.zinosaure.portolan;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * A video a page plays, or a sound: a file, a list of small pieces that the server joins again, or what only the tool of a server can read, such as
 * the page of a platform. Seconds is 0 when nothing tells.
 */
record Video(String url, String page, boolean stream, boolean site, long size, String type, double seconds, boolean audio) {
    /** The page itself: the server has a tool that knows how the great platforms send their videos. */
    static Video on(String page, String from) {
        return new Video(page, from, false, true, 0, "", 0, false);
    }

    static List<Video> all(String text) {
        List<Video> videos = new ArrayList<>();

        try {
            JSONArray list = new JSONArray(text);

            for (int i = 0; i < list.length(); i++) {
                JSONObject one = list.getJSONObject(i);

                if (one.optString("url").matches("(?i)https?://.*")) {
                    videos.add(new Video(one.optString("url"), one.optString("page"), one.optBoolean("stream"), one.optBoolean("site"), one.optLong("size"), one.optString("type"), one.optDouble("seconds", 0), one.optBoolean("sound")));
                }
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return videos;
    }

    Video lasting(double known) {
        return new Video(url, page, stream, site, size, type, known, audio);
    }

    /**
     * What to offer for the one being watched: itself when it is recognised, by its address or by how long it lasts, else those it could
     * be. An advert played before it, whose length is another, is not one of them.
     */
    static List<Video> watched(List<Video> found, String source, double seconds) {
        for (Video one : found) {
            if (one.url.equals(source)) {
                return List.of(one);
            }
        }

        if (seconds <= 0) {
            return found;
        }
        List<Video> same = new ArrayList<>(), unsure = new ArrayList<>();

        for (Video one : found) {
            if (one.seconds == 0) {
                unsure.add(one);
            } else if (Math.abs(one.seconds - seconds) <= Math.max(2, seconds / 50)) {
                same.add(one);
            }
        }
        // The same film is often there in two ways: the one this app reads by itself.
        same.sort((a, b) -> Boolean.compare(a.site, b.site));

        return same.isEmpty() ? unsure : List.of(same.get(0));
    }

    String extension(boolean sound) {
        if (audio) {
            Matcher last = Pattern.compile("(?i)\\.(mp3|m4a|aac|ogg|oga|opus|flac|wav)$").matcher(url.replaceFirst("[?#].*", ""));

            return last.find() ? last.group().toLowerCase(Locale.ROOT) : type.contains("ogg") ? ".ogg" : type.contains("flac") ? ".flac" : type.contains("wav") ? ".wav"
                    : type.contains("webm") ? ".webm" : type.contains("mp4") || type.contains("aac") ? ".m4a" : ".mp3";
        }

        if (sound) {
            return ".m4a";
        }

        return stream || site || !type.contains("webm") ? ".mp4" : ".webm";
    }
}
