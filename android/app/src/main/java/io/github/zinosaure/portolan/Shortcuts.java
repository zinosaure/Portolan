package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

/** The folders and files kept at hand, on this phone only: see Favourites for how they are shown. */
final class Shortcuts {
    /** Called: the name one gave it, or nothing. Group: the folder of favourites it is in, or nothing. */
    record Pin(RemoteFile file, String called, String group) {
    }

    private final SharedPreferences saved;

    Shortcuts(Context context) {
        saved = context.getSharedPreferences("shortcuts", Context.MODE_PRIVATE);
    }

    List<Pin> all() {
        List<Pin> all = new ArrayList<>();

        try {
            JSONArray list = new JSONArray(saved.getString("list", "[]"));

            for (int i = 0; i < list.length(); i++) {
                JSONObject one = list.getJSONObject(i);
                all.add(new Pin(RemoteFile.kept(one), one.optString("called"), one.optString("group")));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return all;
    }

    private static boolean same(RemoteFile a, RemoteFile b) {
        return a.server().equals(b.server()) && a.root().equals(b.root()) && a.path().equals(b.path());
    }

    boolean has(RemoteFile file) {
        return all().stream().anyMatch(one -> same(one.file, file));
    }

    void set(RemoteFile file, boolean kept) {
        List<Pin> all = all();
        all.removeIf(one -> same(one.file, file));

        if (kept) {
            all.add(new Pin(file, "", ""));
        }
        write(all);
    }

    void arrange(RemoteFile file, String called, String group) {
        List<Pin> all = all();
        all.replaceAll(one -> same(one.file, file) ? new Pin(one.file, called, group) : one);
        write(all);
    }

    void forget(String server) {
        List<Pin> all = all();
        all.removeIf(one -> one.file.server().equals(server));
        write(all);
    }

    private void write(List<Pin> all) {
        JSONArray list = new JSONArray();

        try {
            for (Pin one : all) {
                list.put(one.file.keep().put("called", one.called).put("group", one.group));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        saved.edit().putString("list", list.toString()).apply();
    }
}
