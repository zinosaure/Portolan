package io.github.zinosaure.portolan;

import android.app.Activity;
import android.text.format.Formatter;
import android.view.View;
import android.view.ViewGroup;
import android.widget.BaseAdapter;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

/** Walks through the folders the server offers, in one panel. */
final class FolderPicker {
    private record Line(int icon, String name, String about, Server.Folder folder) {
    }

    private final Activity activity;
    private final Server server;
    private final Consumer<Server.Folder> chosen;
    private Runnable cancelled = () -> { };
    private int question = R.string.choose_folder;
    private boolean anywhere, clouds;

    private final List<Line> lines = new ArrayList<>();
    private Lines adapter;
    private Sheet sheet;
    private FrameLayout way;
    private LinearLayout answers;
    private Server.Folder at; // null among the places
    private int generation;

    FolderPicker(Activity activity, Server server, Consumer<Server.Folder> chosen) {
        this.activity = activity;
        this.server = server;
        this.chosen = chosen;
    }

    FolderPicker orElse(Runnable cancelled) {
        this.cancelled = cancelled;

        return this;
    }

    FolderPicker asking(int question) {
        this.question = question;

        return this;
    }

    /** Those that can only be looked at too: it is not to put something there. */
    FolderPicker anywhere() {
        anywhere = true;

        return this;
    }

    /** The clouds too: not everything can be put there. */
    FolderPicker withClouds() {
        clouds = true;

        return this;
    }

    void showRoots() {
        sheet = new Sheet(activity).head(question);
        way = new FrameLayout(activity);
        sheet.pin(way);
        adapter = new Lines();
        ListView list = new ListView(activity);
        list.setDivider(null);
        list.setAdapter(adapter);
        list.setOnItemClickListener((parent, view, i, id) -> show(lines.get(i).folder));
        sheet.list(list, activity.getResources().getDisplayMetrics().heightPixels * 45 / 100);
        answers = Ui.line(activity);
        answers.setPadding(Ui.dp(activity, 16), Ui.dp(activity, 8), Ui.dp(activity, 16), Ui.dp(activity, 12));
        LinearLayout.LayoutParams half = new LinearLayout.LayoutParams(0, -1, 1);
        half.rightMargin = Ui.dp(activity, 10);

        if (!anywhere) {
            answers.addView(Ui.secondary(activity, R.string.make_folder, this::create), half);
        }
        answers.addView(Ui.primary(activity, R.string.choose_here, () -> {
            sheet.dismiss();
            chosen.accept(at);
        }), new LinearLayout.LayoutParams(0, -1, 1));
        sheet.foot(answers);
        sheet.whenCancelled(cancelled).whenBack(() -> {
            if (at == null) {
                sheet.cancel();
            } else {
                show(at.dir().isEmpty() ? null : at.parent());
            }
        });
        show(null);
        sheet.show();
    }

    private void show(Server.Folder folder) {
        int asked = ++generation;

        if (folder == null) {
            server.<JSONArray>call("places", new JSONObject(), places -> {
                if (asked != generation) {
                    return;
                }
                List<Line> found = new ArrayList<>();

                for (Shortcuts.Pin pin : anywhere ? List.<Shortcuts.Pin>of() : new Shortcuts(activity).all()) {
                    RemoteFile one = pin.file();

                    if (one.folder() && one.server().equals(server.id)) {
                        found.add(new Line(R.drawable.pin, pin.called().isEmpty() ? one.label() : pin.called(), one.inside().label(activity), one.inside()));
                    }
                }

                for (int i = 0; i < places.length(); i++) {
                    JSONObject place = places.optJSONObject(i);
                    boolean fixed = place.optBoolean("readOnly");

                    if (place.has("within") || fixed && !anywhere) {
                        continue;
                    }
                    found.add(new Line(R.drawable.disk, place.optString("name"), fixed ? activity.getString(R.string.read_only) : activity.getString(R.string.free,
                            Formatter.formatShortFileSize(activity, place.optLong("free"))), server.folder(place.optString("name"), "")));
                }
                arrive(null, found);

                if (clouds) {
                    addClouds(asked);
                }
            }, this::fail);

            return;
        }
        CodeDialog.<JSONArray>call(activity, server, "folders", folder.json(server.showsHidden()), names -> {
            if (asked != generation) {
                return;
            }
            List<Line> found = new ArrayList<>();

            for (String name : Server.strings(names)) {
                found.add(new Line(R.drawable.folder, name, "", folder.child(name)));
            }
            arrive(folder, found);
        }, this::fail);
    }

    /** After the rest: they may take time to answer. Those that do not are left out. */
    private void addClouds(int asked) {
        server.<JSONObject>call("clouds", new JSONObject(), answer -> {
            JSONArray found = answer.optJSONArray("clouds");

            for (int i = 0; asked == generation && found != null && i < found.length(); i++) {
                JSONObject cloud = found.optJSONObject(i);

                if (cloud.optBoolean("online")) {
                    long total = cloud.optLong("total"); // 0 when it does not say
                    lines.add(new Line(R.drawable.cloud, cloud.optString("name"), total == 0 ? "" : activity.getString(R.string.free,
                            Formatter.formatShortFileSize(activity, total - cloud.optLong("used"))), server.folder(RemoteFile.CLOUD + cloud.optString("name"), "")));
                }
            }
            adapter.notifyDataSetChanged();
        }, error -> { });
    }

    private void arrive(Server.Folder folder, List<Line> found) {
        at = folder;
        lines.clear();
        lines.addAll(found);
        adapter.notifyDataSetChanged();
        way.removeAllViews();
        way.addView(Ui.crumbs(activity, at == null ? List.of() : Ui.parts(at), i -> show(i == 0 ? null : Ui.part(at, i))));
        answers.setVisibility(at == null ? View.INVISIBLE : View.VISIBLE);
    }

    private void create() {
        Sheet.ask(activity, R.string.make_folder, at.label(activity), "", R.string.create, name -> {
            Server.Folder folder = at.child(name);
            CodeDialog.call(activity, server, "mkdir", folder.json(), nothing -> show(folder), this::say);
        });
    }

    private void fail(String message) {
        say(message);

        if (at == null && lines.isEmpty()) {
            sheet.cancel(); // nothing to choose from
        }
    }

    private void say(String message) {
        Toast.makeText(activity, message, Toast.LENGTH_LONG).show();
    }

    private final class Lines extends BaseAdapter {
        @Override
        public int getCount() {
            return lines.size();
        }

        @Override
        public Object getItem(int i) {
            return lines.get(i);
        }

        @Override
        public long getItemId(int i) {
            return i;
        }

        @Override
        public View getView(int i, View reused, ViewGroup parent) {
            Line line = lines.get(i);
            Ui.Row row = reused instanceof Ui.Row again ? again : new Ui.Row(activity);
            row.setMinimumHeight(Ui.dp(activity, 56));

            return row.fill(line.icon, line.name, line.about);
        }
    }
}
