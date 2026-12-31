package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.net.Uri;
import android.os.Bundle;
import android.text.format.Formatter;
import android.view.View;
import android.view.ViewGroup;
import android.widget.BaseAdapter;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.text.Normalizer;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

/**
 * What a page links to that can be downloaded: files, and the folders of the pages called "Index of". The kinds of files are ticked or not,
 * then each file. What is ticked all goes to one folder.
 */
public final class PageFilesActivity extends BaseActivity {
    /** Dir: below the folder where all goes, for what comes from a folder of the page. */
    private record Linked(String url, String name, String about, boolean folder, String dir, String type) {
        static Linked of(JSONObject one) throws JSONException {
            return new Linked(one.getString("url"), one.getString("name"), one.optString("about"), one.optBoolean("folder"), one.optString("dir"), one.optString("type"));
        }

        /** Its extension, or what the site says of it when it has none. */
        String kind() {
            Matcher end = EXTENSION.matcher(name);

            return end.find() ? end.group().toLowerCase(Locale.ROOT) : type;
        }
    }

    private static final Pattern EXTENSION = Pattern.compile("\\.[A-Za-z0-9]{1,8}$");
    /** What a page is made of, rather than what one comes for: not ticked at first. */
    private static final Pattern WORDS = Pattern.compile("\\.(txt|md|nfo|log|x?html?|php\\d?|aspx?|css|m?js|json|xml|map)|text/.*|application/(javascript|json|xml|xhtml.*)");
    private static final int MOST_KINDS = 12;

    private static Tab from; // the page it is about

    private final List<Linked> all = new ArrayList<>(), shown = new ArrayList<>();
    private final Set<Linked> chosen = new LinkedHashSet<>();
    private String query = "";
    private boolean probed;
    private String told = ""; // of the links that were asked about
    private Tab tab;
    private Server server;
    private Ui.Header header;
    private TextView go;
    private Rows rows;
    private LinearLayout kinds;

    static int count(Tab tab) {
        try {
            return new JSONArray(tab.files).length();
        } catch (JSONException e) {
            throw new IllegalStateException(e); // made by our own script
        }
    }

    static void open(Context context, Tab tab) {
        from = tab;
        context.startActivity(new Intent(context, PageFilesActivity.class));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        tab = from;

        if (tab == null) { // Android stopped the app meanwhile: the page is no longer there
            finish();

            return;
        }
        server = new Server(this);

        try {
            JSONArray files = new JSONArray(tab.files);

            for (int i = 0; i < files.length(); i++) {
                add(Linked.of(files.getJSONObject(i)));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        header = new Ui.Header(this, getString(R.string.page_files));
        header.action(R.drawable.search, R.string.search, this::filter);
        header.action(R.drawable.select_all, R.string.select_all, this::selectAll);
        rows = new Rows();
        ListView list = new ListView(this);
        list.setDivider(null);
        kinds = Ui.column(this);
        kinds.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 10));
        list.addHeaderView(kinds, null, false);
        list.setAdapter(rows);
        list.setOnItemClickListener((parent, view, i, id) -> {
            if (parent.getItemAtPosition(i) instanceof Linked one) {
                if (!chosen.remove(one)) {
                    chosen.add(one);
                }
                show();
            }
        });
        go = Ui.primary(this, R.string.download, this::open);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(list, new LinearLayout.LayoutParams(-1, 0, 1));
        LinearLayout.LayoutParams around = new LinearLayout.LayoutParams(-1, -2);
        around.setMargins(Ui.dp(this, 16), Ui.dp(this, 8), Ui.dp(this, 16), Ui.dp(this, 14));
        root.addView(go, around);
        setContentView(root);
        show();
    }

    /** The folders first, the rest as the page has it. */
    private void add(Linked one) {
        if (all.stream().anyMatch(other -> other.url.equals(one.url))) {
            return;
        }
        all.add(one);
        all.sort(Comparator.comparing(other -> !other.folder));

        if (!one.folder && !WORDS.matcher(one.kind()).matches()) {
            chosen.add(one);
        }
    }

    private static String fold(String text) {
        return Normalizer.normalize(text, Normalizer.Form.NFD).replaceAll("\\p{M}", "").toLowerCase(Locale.ROOT);
    }

    private void show() {
        shown.clear();
        all.stream().filter(one -> fold(one.name).contains(fold(query))).forEach(shown::add);
        String site = Uri.parse(tab.url).getHost(), count = getResources().getQuantityString(R.plurals.elements, shown.size(), shown.size());
        header.say(query.isEmpty() ? count + " · " + site : count + " · " + getString(R.string.search_for, query));
        go.setText(chosen.isEmpty() ? getString(R.string.tick_files) : chosen.stream().anyMatch(Linked::folder) ? getString(R.string.download_ticked)
                : getResources().getQuantityString(R.plurals.download_files, chosen.size(), chosen.size()));
        go.setEnabled(!chosen.isEmpty());
        go.setAlpha(chosen.isEmpty() ? 0.5f : 1);
        rows.notifyDataSetChanged();
        showKinds();
    }

    /** One box for each kind of file, the most frequent first, and the way to ask about the other links. */
    private void showKinds() {
        kinds.removeAllViews();
        Map<String, List<Linked>> found = shown.stream().filter(one -> !one.folder).collect(Collectors.groupingBy(Linked::kind));
        LinearLayout card = Ui.card(this);
        card.setPadding(Ui.dp(this, 10), Ui.dp(this, 4), Ui.dp(this, 16), Ui.dp(this, 4));
        found.entrySet().stream().sorted((a, b) -> b.getValue().size() - a.getValue().size()).limit(MOST_KINDS).forEach(kind -> {
            List<Linked> some = kind.getValue();
            CheckBox box = new CheckBox(this);
            box.setText(kind.getKey().isEmpty() ? getString(R.string.no_extension) : kind.getKey());
            box.setTextSize(16);
            box.setTypeface(Look.font(this, R.attr.look_body, 600));
            box.setTextColor(Look.color(this, R.attr.look_text));
            box.setButtonTintList(ColorStateList.valueOf(Look.color(this, R.attr.look_accent)));
            box.setMinHeight(Ui.dp(this, 46));
            box.setChecked(chosen.containsAll(some));
            box.setOnClickListener(view -> {
                if (box.isChecked()) {
                    chosen.addAll(some);
                } else {
                    some.forEach(chosen::remove);
                }
                show();
            });
            LinearLayout line = Ui.line(this);
            line.addView(box, new LinearLayout.LayoutParams(0, -2, 1));
            line.addView(Ui.text(this, String.valueOf(some.size()), 14.5f, R.attr.look_muted, 500));
            card.addView(line);
        });

        if (!found.isEmpty()) {
            kinds.addView(card, Ui.wide(this, 0));
        } else if (all.isEmpty()) {
            kinds.addView(Ui.text(this, getString(probed ? R.string.no_link_at_all : R.string.no_link_about), 15, R.attr.look_muted, 400), Ui.wide(this, 6));
        }

        if (!told.isEmpty() && query.isEmpty()) {
            kinds.addView(Ui.text(this, told, 13.5f, R.attr.look_muted, 400), Ui.wide(this, 8));
        }

        if (!probed && query.isEmpty()) {
            kinds.addView(Ui.secondary(this, R.string.probe, this::probe), Ui.wide(this, 6));
        }
    }

    /** The links that say nothing of what they are, "Download" and the like: their site is asked. */
    private void probe() {
        TextView far = Ui.text(this, getString(R.string.probed, 0, 0), 14.5f, R.attr.look_muted, 500);
        ProgressBar bar = DownloadsActivity.bar(this);
        Runnable stop = () -> tab.browser.bridge.walk(tab, new JSONArray(), said -> { });
        Sheet asking = new Sheet(this).head(R.drawable.search, getString(R.string.probe), Uri.parse(tab.url).getHost()).add(bar, 4).add(far, 8).whenCancelled(stop);
        asking.buttons(R.string.cancel, stop, 0).show();
        tab.browser.bridge.probe(tab, said -> {
            if (isDestroyed()) {
                return;
            }
            bar.setMax(Math.max(1, said.optInt("all")));
            bar.setProgress(said.optInt("folders"));
            far.setText(getString(R.string.probed, said.optInt("folders"), said.optInt("walked")));

            if (!said.has("found")) {
                return;
            }
            asking.dismiss();
            probed = said.optInt("more") == 0; // or the next ones, if one asks again
            told = getString(R.string.probe_told, said.optInt("folders"), said.optInt("walked"), said.optInt("left") + said.optInt("shut"));

            try {
                JSONArray found = new JSONArray(said.optString("found"));

                for (int i = 0; i < found.length(); i++) {
                    JSONObject one = found.getJSONObject(i);
                    long size = one.optLong("size");
                    add(Linked.of(one.put("about", size > 0 ? Formatter.formatShortFileSize(this, size) + " · " + one.optString("about") : one.optString("about"))));
                }
            } catch (JSONException e) {
                throw new IllegalStateException(e); // made by our own script
            }
            show();
        });
    }

    private void filter() {
        Sheet.ask(this, R.string.search, getString(R.string.search_page), query, R.string.search, text -> {
            query = text.trim();
            show();
            chosen.retainAll(shown); // nearly all is ticked at first: only what one sees is taken
            show();
        });
    }

    /** The way back ends the search first. */
    @Override
    public void onBackPressed() {
        if (query.isEmpty()) {
            super.onBackPressed();
        } else {
            query = "";
            show();
        }
    }

    /** All that is shown, or none of it when all of it is ticked. */
    private void selectAll() {
        if (chosen.containsAll(shown)) {
            shown.forEach(chosen::remove);
        } else {
            chosen.addAll(shown);
        }
        show();
    }

    /** The folders that are ticked are read first: all that is below them comes too, each file in a folder of the same name. */
    private void open() {
        List<Linked> folders = chosen.stream().filter(Linked::folder).collect(Collectors.toList());

        if (folders.isEmpty()) {
            where();

            return;
        }
        JSONArray asked = new JSONArray();

        try {
            for (Linked one : folders) {
                asked.put(new JSONObject().put("url", one.url).put("name", one.name));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        TextView far = Ui.text(this, getString(R.string.walked, 0, 0), 14.5f, R.attr.look_muted, 500);
        ProgressBar bar = DownloadsActivity.bar(this);
        bar.setIndeterminate(true);
        Runnable stop = () -> tab.browser.bridge.walk(tab, new JSONArray(), said -> { });
        Sheet reading = new Sheet(this).head(R.drawable.folder, getString(R.string.walking), folders.get(0).name + (folders.size() > 1 ? "…" : "")).add(bar, 4).add(far, 8).whenCancelled(stop);
        reading.buttons(R.string.cancel, stop, 0).show();
        tab.browser.bridge.walk(tab, asked, said -> {
            if (isDestroyed()) {
                return;
            }
            far.setText(getString(R.string.walked, said.optInt("folders"), said.optInt("walked")));

            if (!said.has("found")) {
                return;
            }
            reading.dismiss();
            folders.forEach(chosen::remove);

            try {
                JSONArray found = new JSONArray(said.optString("found"));

                for (int i = 0; i < found.length(); i++) {
                    chosen.add(Linked.of(found.getJSONObject(i)));
                }
            } catch (JSONException e) {
                throw new IllegalStateException(e); // made by our own script
            }
            show();

            if (chosen.isEmpty()) {
                Sheet.say(this, getString(R.string.walking), getString(said.optInt("missed") > 0 ? R.string.walk_missed : R.string.walk_nothing));
            } else if (said.optInt("missed") > 0 || said.optBoolean("more")) {
                String count = getResources().getQuantityString(R.plurals.elements, chosen.size(), chosen.size());
                Sheet.confirm(this, getString(R.string.walk_partly, count), getString(said.optBoolean("more") ? R.string.walk_more : R.string.walk_missed), R.string.go_with_them, this::where);
            } else {
                where();
            }
        });
    }

    private void where() {
        if (!server.paired()) {
            PhoneFolder.ask(this, getResources().getQuantityString(R.plurals.elements, chosen.size(), chosen.size()), () -> send(null), () -> { });

            return;
        }
        Servers.ask(this, R.string.which_server, picked -> new FolderPicker(this, picked, folder -> {
            server = picked;
            send(folder);
        }).withClouds().showRoots(), () -> { });
    }

    /** To this folder of the server, or to the phone when it is null. Each site is told its own cookies, and no other's. */
    private void send(Server.Folder to) {
        Map<String, List<Linked>> bySite = chosen.stream().collect(Collectors.groupingBy(one -> Uri.parse(one.url).getScheme() + "://" + Uri.parse(one.url).getAuthority(),
                LinkedHashMap::new, Collectors.toList()));

        int[] left = {bySite.size()};
        Runnable sent = () -> {
            if (--left[0] == 0) {
                Toast.makeText(this, getResources().getQuantityString(R.plurals.sent_files, chosen.size(), chosen.size()), Toast.LENGTH_LONG).show();
                startActivity(new Intent(this, DownloadsActivity.class));
                finish();
            }
        };
        go.setEnabled(false);

        for (List<Linked> some : bySite.values()) {
            tab.browser.bridge.wouldSend(some.get(0).url, tab.url, tab.secret, false, request -> {
                JSONObject headers = headers(request);

                if (to == null) {
                    some.forEach(one -> PhoneTransfers.save(this, new Web.Order(one.url, headers, one.name, false, false, 0, Exits.route())));
                    sent.run();

                    return;
                }
                JSONObject order = to.json();
                JSONArray orders = new JSONArray();

                try {
                    for (Linked one : some) {
                        orders.put(new JSONObject().put("url", one.url).put("name", one.name).put("below", one.dir));
                    }
                    Exits.mark(order).put("orders", orders).put("headers", headers);
                } catch (JSONException e) {
                    throw new IllegalStateException(e);
                }
                CodeDialog.<JSONObject>call(this, server, "addall", order, answer -> {
                    server.setLastFolder(to);
                    DownloadWatcher.watchAll(this, server, Server.strings(answer.optJSONArray("jobs")));
                    sent.run();
                }, error -> {
                    go.setEnabled(true);

                    if (!isFinishing()) {
                        Sheet.say(this, getString(R.string.not_sent), error);
                    }
                });
            });
        }
    }

    private static JSONObject headers(JSONObject request) {
        JSONObject headers = new JSONObject();

        try {
            JSONArray sent = request == null ? new JSONArray() : request.getJSONArray("headers");

            for (int i = 0; i < sent.length(); i++) {
                headers.put(sent.getJSONArray(i).getString(0), sent.getJSONArray(i).getString(1));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return headers;
    }

    private final class Rows extends BaseAdapter {
        @Override
        public int getCount() {
            return shown.size();
        }

        @Override
        public Object getItem(int i) {
            return shown.get(i);
        }

        @Override
        public long getItemId(int i) {
            return i;
        }

        @Override
        public View getView(int i, View reused, ViewGroup parent) {
            Ui.Row row = reused instanceof Ui.Row again ? again : new Ui.Row(PageFilesActivity.this);
            Linked one = shown.get(i);
            boolean ticked = chosen.contains(one);
            row.fill(ticked ? R.drawable.check : new RemoteFile("", "", "", one.name, one.folder, 0, 0, false, false).icon(), one.name, one.about);
            row.setSelected(ticked);
            row.setBackgroundColor(ticked ? Look.color(PageFilesActivity.this, R.attr.look_tint) : 0);

            return row;
        }
    }
}
