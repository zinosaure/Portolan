package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

/** What a person types often in the terminal of a server: a command, a whole script, or only words. Kept on this phone. */
final class Commands {
    /** Run: it is not only put on the prompt. */
    record Command(String name, String text, boolean run) {
        /** Its beginning, to recognise it. */
        String start() {
            return text.lines().map(String::trim).filter(line -> !line.isEmpty()).findFirst().orElse("");
        }
    }

    private final SharedPreferences saved;

    Commands(Context context, String server) {
        saved = context.getSharedPreferences("commands-" + server, Context.MODE_PRIVATE);
    }

    List<Command> all() {
        List<Command> all = new ArrayList<>();

        try {
            JSONArray list = new JSONArray(saved.getString("list", "[]"));

            for (int i = 0; i < list.length(); i++) {
                JSONObject one = list.getJSONObject(i);
                all.add(new Command(one.getString("name"), one.getString("text"), one.getBoolean("run")));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return all;
    }

    /** In the place of another, or after the last one when that is negative. Null takes it away. */
    void put(int place, Command command) {
        List<Command> all = all();

        if (place < 0 || place >= all.size()) {
            all.add(command);
        } else {
            all.set(place, command);
        }
        JSONArray list = new JSONArray();

        try {
            for (Command one : all) {
                if (one != null) {
                    list.put(new JSONObject().put("name", one.name).put("text", one.text).put("run", one.run));
                }
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        saved.edit().putString("list", list.toString()).apply();
    }

    void forget() {
        saved.edit().clear().apply();
    }
}
