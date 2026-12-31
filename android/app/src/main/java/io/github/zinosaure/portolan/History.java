package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

/** The films and music played lately, and where each one stopped. */
final class History {
    private static final int KEPT = 40;

    record Played(RemoteFile file, long position, long duration) {
        boolean unfinished() {
            return position > 0 && duration > 0;
        }
    }

    private final SharedPreferences saved;

    History(Context context) {
        saved = context.getSharedPreferences("played", Context.MODE_PRIVATE);
    }

    List<Played> all() {
        List<Played> all = new ArrayList<>();

        try {
            JSONArray list = new JSONArray(saved.getString("list", "[]"));

            for (int i = 0; i < list.length(); i++) {
                JSONObject one = list.getJSONObject(i);
                all.add(new Played(RemoteFile.kept(one), one.optLong("position"), one.optLong("duration")));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return all;
    }

    long position(RemoteFile file) {
        for (Played one : all()) {
            if (same(one.file, file)) {
                return one.position;
            }
        }

        return 0;
    }

    private static boolean same(RemoteFile a, RemoteFile b) {
        return a.uri().equals(b.uri());
    }

    void put(RemoteFile file, long position, long duration) {
        List<Played> all = all();
        all.removeIf(one -> same(one.file, file));
        all.add(0, new Played(file, position, duration));
        write(all);
    }

    void remove(RemoteFile file) {
        List<Played> all = all();
        all.removeIf(one -> same(one.file, file));
        write(all);
    }

    void forget(String server) {
        List<Played> all = all();
        all.removeIf(one -> one.file.server().equals(server));
        write(all);
    }

    void clear() {
        saved.edit().clear().apply();
    }

    private void write(List<Played> all) {
        JSONArray list = new JSONArray();

        try {
            for (Played one : all.subList(0, Math.min(all.size(), KEPT))) {
                list.put(one.file.keep().put("position", one.position).put("duration", one.duration));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        saved.edit().putString("list", list.toString()).apply();
    }
}
