package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;

/**
 * What this phone sends and receives, told the way a server tells its own jobs, to be shown in the same list. Kept when something begins
 * or ends; how far it is only lives in memory. Any thread.
 */
final class Exchanges {
    static final String DOWN = "down", UP = "up", WEB = "web"; // from a server, to a server, from a site
    private static final int MOST = 60;

    private static Map<String, JSONObject> all; // the oldest first

    /** What to change, and the only place where these JSON objects are written to. */
    interface Change {
        void to(JSONObject one) throws JSONException;
    }

    private static SharedPreferences saved(Context context) {
        return context.getSharedPreferences("exchanges", Context.MODE_PRIVATE);
    }

    private static Map<String, JSONObject> all(Context context) {
        if (all != null) {
            return all;
        }
        all = new LinkedHashMap<>();

        try {
            JSONArray kept = new JSONArray(saved(context).getString("all", "[]"));

            for (int i = 0; i < kept.length(); i++) {
                JSONObject one = kept.getJSONObject(i);

                if (going(one)) { // Android stopped the app meanwhile
                    one.put("state", "failed").put("error", context.getString(R.string.interrupted));
                }
                all.put(one.getString("id"), one);
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e); // written below
        }

        return all;
    }

    private static void save(Context context) {
        // Never what is still to come: a page can give more files at once than are kept. What failed goes last, one may want to try it again.
        List<JSONObject> ended = all.values().stream().filter(one -> !going(one)).sorted(Comparator.comparing(one -> one.optString("state").equals("failed"))).collect(Collectors.toList());
        ended.stream().limit(Math.max(0, ended.size() - MOST)).forEach(one -> all.remove(one.optString("id")));
        saved(context).edit().putString("all", new JSONArray(all.values()).toString()).apply();
    }

    static boolean going(JSONObject one) {
        return one.optString("state").equals("running") || one.optString("state").equals("queued");
    }

    /** Where: the folder it goes to, for people. Again: what it takes to do it once more, or null. */
    static synchronized String add(Context context, String way, String name, long size, String where, JSONObject again) {
        byte[] random = new byte[6];
        new SecureRandom().nextBytes(random);
        StringBuilder id = new StringBuilder();

        for (byte b : random) {
            id.append(String.format("%02x", b));
        }

        try {
            all(context).put(id.toString(), new JSONObject().put("id", id.toString()).put("here", true).put("way", way).put("name", name).put("state", "queued")
                    .put("size", size).put("received", 0).put("where", where).put("again", again).put("added", System.currentTimeMillis()));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        save(context);

        return id.toString();
    }

    /** Does nothing when it was taken off the list. */
    static synchronized void change(Context context, String id, Change change) {
        JSONObject one = all(context).get(id);

        if (one == null) {
            return;
        }

        try {
            change.to(one);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        save(context);
    }

    /** The speed is smoothed, since the time left is told from it. */
    static synchronized void progress(String id, long at, long size) {
        JSONObject one = all == null ? null : all.get(id);

        if (one == null) {
            return;
        }
        long now = System.currentTimeMillis(), since = now - one.optLong("measured", now);

        try {
            one.put("received", at).put("size", size);

            if (!one.has("measured") || at < one.optLong("before")) {
                one.put("measured", now).put("before", at);
            } else if (since >= 1000) {
                long speed = 1000 * (at - one.optLong("before")) / since, before = one.optLong("speed");
                one.put("speed", before == 0 ? speed : (3 * before + speed) / 4).put("measured", now).put("before", at);
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    /** A copy, or null. */
    static synchronized JSONObject get(Context context, String id) {
        JSONObject one = all(context).get(id);

        return one == null ? null : copy(one);
    }

    private static JSONObject copy(JSONObject one) {
        try {
            return new JSONObject(one.toString());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    /** Copies, the newest first. */
    static synchronized List<JSONObject> list(Context context) {
        List<JSONObject> list = new ArrayList<>();

        for (JSONObject one : all(context).values()) {
            list.add(0, copy(one));
        }

        return list;
    }

    static synchronized void remove(Context context, String id) {
        if (all(context).remove(id) != null) {
            save(context);
        }
    }
}
