package io.github.zinosaure.portolan;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.text.format.DateUtils;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.AbsListView;
import android.widget.BaseAdapter;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import java.util.stream.Collectors;

/** The server's folders: the places it offers, then what is inside them. */
public final class FilesActivity extends LockedActivity {
    private static final int PAGE = 200, MOST = 500, UPLOAD = 1;

    /**
     * Right: what a friend allows in this one, "read", "add" or "change", which a cloud does, or "erase" when what is deleted there may be
     * so for good. Empty for ours. Silent: why it does not answer.
     */
    private record Place(String name, boolean readOnly, long free, long used, long total, String path, String kind, String right, String silent) {
        boolean cloud() {
            return name.startsWith(RemoteFile.CLOUD);
        }

        String friend() {
            return right.isEmpty() ? "" : name.substring(1, name.indexOf('/'));
        }

        String label() {
            return right.isEmpty() ? name : name.substring(name.indexOf('/') + 1);
        }
    }

    /** Something else than a folder to go to, below the places. */
    private record Tool(int icon, int title, int about, Class<?> screen) {
    }

    private record Trashed(String id, String root, String dir, String name, boolean folder, long size, long at) {
    }

    /** What "Coller ici" will bring, kept from one folder to the next. */
    private record Clipboard(String root, JSONArray items, int count, boolean cut) {
    }

    private static final Map<String, Place> places = new HashMap<>(), guests = new LinkedHashMap<>(); // guests: those of friends, and the clouds
    private static Clipboard clipboard;
    private static Server.Folder last; // to find the same folder again when coming back
    private static String of = ""; // the server these three are about

    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable follow = this::follow, rescan = () -> scan(false);
    private final Set<String> followed = new HashSet<>(); // jobs whose result will show here
    private Server server;
    private Shortcuts shortcuts;
    private Library library;
    private Favourites favourites;
    private Ui.Header header;
    private FrameLayout way;
    private LinearLayout bottom;
    private View navigation; // null for the look that has none
    private Rows rows;

    private final List<Object> shown = new ArrayList<>(); // a heading, Place, Tool, RemoteFile, Trashed, or what Favourites arranges
    private final Set<RemoteFile> selected = new LinkedHashSet<>();
    private Server.Folder at; // null among the places
    private RemoteFile toOpen; // once its folder is there
    private String query = "", sort = "name", about = "";
    private Special special = Special.NONE;
    private boolean descending, more, selectingAll, ready, visible, visiting; // visiting: another screen sent here for this list
    private boolean hiddenAllowed; // by the owner of the server, as it said with the last folder
    private int generation, loaded; // answers to an older question are dropped

    /** What the list shows of a place, instead of its folders. */
    enum Special {NONE, TRASH, LARGE, DUPLICATES}

    static void show(Context context, String root, Special what) {
        context.startActivity(new Intent(context, FilesActivity.class).putExtra("root", root).putExtra("dir", "").putExtra("show", what.name())
                .addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
    }

    /** What was deleted, from all the places. */
    static void trash(Context context) {
        context.startActivity(new Intent(context, FilesActivity.class).putExtra("show", Special.TRASH.name()).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
    }

    /** Goes straight to a folder. */
    static void open(Context context, Server.Folder folder) {
        go(context, folder.server(), new Intent(context, FilesActivity.class).putExtra("root", folder.root()).putExtra("dir", folder.dir()));
    }

    /** The screens show one server: going to a folder of another one changes it. */
    private static void go(Context context, String server, Intent intent) {
        Server wanted = Server.of(context, server);

        if (wanted.current()) {
            context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
        } else {
            wanted.choose();
            context.startActivities(new Intent[]{HomeActivity.fresh(context), intent});
        }
    }

    /** Goes to a folder, or opens a file from the folder it is in. */
    static void open(Context context, RemoteFile file) {
        if (file.folder()) {
            open(context, file.inside());
        } else {
            go(context, file.server(), file.into(new Intent(context, FilesActivity.class)));
        }
    }

    @Override
    Places part() {
        return Places.FILES;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);

        if (!server.id.equals(of)) {
            of = server.id;
            places.clear();
            guests.clear();
            clipboard = null;
            last = null;
        }
        shortcuts = new Shortcuts(this);
        library = new Library(this);
        favourites = new Favourites(this, library, new Favicons(this, null), this::refreshQuietly);
        header = new Ui.Header(this, "");
        header.detail.setMaxLines(2);
        way = new FrameLayout(this);

        rows = new Rows();
        ListView list = new ListView(this);
        list.setAdapter(rows);
        list.setDivider(null);
        list.setOnItemClickListener((parent, view, i, id) -> tap(shown.get(i)));
        list.setOnItemLongClickListener((parent, view, i, id) -> {
            if (at == null || !(shown.get(i) instanceof RemoteFile file)) {
                return false;
            }
            toggle(file);

            return true;
        });
        list.setOnScrollListener(new AbsListView.OnScrollListener() {
            @Override
            public void onScrollStateChanged(AbsListView view, int state) {
            }

            @Override
            public void onScroll(AbsListView view, int first, int visible, int total) {
                if (more && first + visible + 30 > total) {
                    nextPage(PAGE);
                }
            }
        });

        bottom = Ui.line(this);
        bottom.setVisibility(View.GONE);

        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(way);
        root.addView(list, new LinearLayout.LayoutParams(-1, 0, 1));
        LinearLayout.LayoutParams floating = new LinearLayout.LayoutParams(-1, -2);
        floating.setMargins(Ui.dp(this, 12), Ui.dp(this, 4), Ui.dp(this, 12), Ui.dp(this, 8));
        root.addView(bottom, floating);
        navigation = Ui.addNavigation(this, root, Places.FILES);
        setContentView(root);
        at = last;
        aim(getIntent());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);

        if (aim(intent) && ready) {
            refresh();
        }
    }

    /** Where another screen wants to go. */
    private boolean aim(Intent intent) {
        String root = intent.getStringExtra("root");

        if (root == null && Special.TRASH.name().equals(intent.getStringExtra("show"))) {
            intent.removeExtra("show");
            at = null;
            query = "";
            special = Special.TRASH;
            visiting = true;

            return true;
        }

        if (root == null) {
            return false;
        }
        intent.removeExtra("root"); // once: not again when the screen is made anew
        at = server.folder(root, intent.getStringExtra("dir"));
        toOpen = intent.hasExtra("name") ? RemoteFile.from(intent.putExtra("root", root).putExtra("server", server.id)) : null;
        intent.removeExtra("root");
        query = "";
        special = intent.hasExtra("show") ? Special.valueOf(intent.getStringExtra("show")) : Special.NONE;
        visiting = special != Special.NONE;

        return true;
    }

    @Override
    void unlocked() {
        ready = true;
        refresh();
    }

    @Override
    protected void onStart() {
        super.onStart();
        visible = true;

        if (!followed.isEmpty()) {
            follow();
        }

        if (ready && at == null && special == Special.NONE && selected.isEmpty()) {
            refreshQuietly(); // a cloud or a friend may have come meanwhile
        }
    }

    @Override
    protected void onStop() {
        super.onStop();
        visible = false;
        clock.removeCallbacks(follow);
    }

    @Override
    protected void onDestroy() {
        library.close();
        super.onDestroy();
    }

    @Override
    public void onBackPressed() {
        if (!selected.isEmpty()) {
            clearSelection();
        } else if (visiting) {
            finish();
        } else if (!query.isEmpty() || special != Special.NONE) {
            query = "";
            special = Special.NONE;
            refresh();
        } else if (at == null) {
            super.onBackPressed();
        } else {
            go(at.dir().isEmpty() ? null : at.parent());
        }
    }

    /** Null for the places. */
    private void go(Server.Folder folder) {
        at = folder;
        query = "";
        special = Special.NONE;
        visiting = false;
        refresh();
    }

    // Loading

    private static JSONObject json(Object... pairs) {
        try {
            JSONObject json = new JSONObject();

            for (int i = 0; i < pairs.length; i += 2) {
                json.put((String) pairs[i], pairs[i + 1]);
            }

            return json;
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private Place place() {
        return places.getOrDefault(at.root(), guests.get(at.root()));
    }

    /** Renaming, deleting. */
    private boolean canChange() {
        return at != null && place() != null && !place().readOnly && !place().right.equals("add");
    }

    /** Bringing something in. */
    private boolean canAdd() {
        return at != null && place() != null && !place().readOnly;
    }

    /** Ours: what a friend has can be looked at and copied, not much else. */
    private boolean ours() {
        return at != null && place() != null && place().right.isEmpty();
    }

    /** Moving, and copies side by side: a cloud does it by itself, inside it. */
    private boolean canMove() {
        return canChange() && (ours() || place().cloud());
    }

    private boolean canPaste() {
        if (clipboard == null || !canAdd()) {
            return false;
        }
        boolean away = clipboard.root.startsWith("@");

        return ours() ? !away || !clipboard.cut : !away && !clipboard.cut || place().cloud() && clipboard.root.equals(at.root());
    }

    private void refresh() {
        shown.clear();
        rows.notifyDataSetChanged();
        say(getString(R.string.loading));
        load(PAGE);
    }

    /** Leaves what is on screen until the answer comes. */
    private void refreshQuietly() {
        load(Math.min(MOST, Math.max(PAGE, loaded)));
    }

    private void load(int count) {
        generation++;
        more = selectingAll = false;
        loaded = 0;
        selected.clear();
        select();
        clock.removeCallbacks(rescan);

        if (special == Special.NONE && query.isEmpty()) {
            last = at;
        }
        way.removeAllViews();

        if (special == Special.TRASH) {
            way.addView(Ui.crumbs(this, List.of(getString(R.string.trash)), i -> go(null)));
        } else if (at != null) {
            List<String> parts = Ui.parts(at);

            if (special != Special.NONE) {
                parts = List.of(at.root(), specialTitle());
            } else if (!query.isEmpty()) {
                parts.add(getString(R.string.search_for, query));
            }
            way.addView(Ui.crumbs(this, parts, i -> go(i == 0 ? null : Ui.part(at, i))));
        }

        if (special == Special.TRASH) {
            this.<JSONObject>ask("trashed", json(), found -> showTrash(found.optJSONArray("items"), found.optInt("days")));
        } else if (at == null) {
            this.<JSONArray>ask("places", json(), found -> {
                learn(found);
                showPlaces(found);
                askGuests(() -> {
                    showPlaces(found);
                    rows.notifyDataSetChanged();
                });
            });
        } else if (place() == null && at.asFile().away()) {
            askGuests(() -> {
                if (place() == null) {
                    at = null; // taken back
                }
                load(count);
            });
        } else if (place() == null) {
            this.<JSONArray>ask("places", json(), found -> {
                learn(found);

                if (place() == null) {
                    at = null; // no longer offered
                }
                load(count);
            });
        } else if (special != Special.NONE) {
            scan(false);
        } else {
            nextPage(count);
        }
    }

    /** Ignores the answer when the screen has moved on. */
    private <T> void ask(String op, JSONObject arguments, Consumer<T> done) {
        int asked = generation;
        CodeDialog.<T>call(this, server, op, arguments, data -> {
            if (asked != generation || isFinishing()) {
                return;
            }
            done.accept(data);
            rows.notifyDataSetChanged();
        }, error -> {
            if (asked != generation) {
                return;
            }
            shown.clear();
            rows.notifyDataSetChanged();
            say(error);
        });
    }

    /** After the rest: a friend or a cloud may take time to answer, or not answer at all. */
    private void askGuests(Runnable then) {
        int asked = generation;
        boolean cloud = at == null || at.asFile().inCloud(), friend = at == null || !at.asFile().inCloud();

        if (cloud) {
            askClouds(asked, then);
        }

        if (friend) {
            askFriends(asked, then);
        }
    }

    private void askClouds(int asked, Runnable then) {
        server.<JSONObject>call("clouds", json(), answer -> {
            JSONArray clouds = answer.optJSONArray("clouds");
            guests.keySet().removeIf(name -> name.startsWith(RemoteFile.CLOUD));

            for (int i = 0; clouds != null && i < clouds.length(); i++) {
                JSONObject cloud = clouds.optJSONObject(i);
                String name = RemoteFile.CLOUD + cloud.optString("name");
                guests.put(name, new Place(name, false, cloud.optLong("total") - cloud.optLong("used"), cloud.optLong("used"), cloud.optLong("total"), "", "",
                        cloud.optString("kind").equals(CloudActivity.WEBDAV) ? "erase" : "change", cloud.optString("error")));
            }

            if (asked == generation && !isFinishing()) {
                then.run();
            }
        }, error -> {
            if (asked == generation && at != null) {
                say(error);
            }
        });
    }

    private void askFriends(int asked, Runnable then) {
        server.<JSONObject>call("friends", json(), answer -> {
            JSONArray friends = answer.optJSONArray("friends");
            guests.keySet().removeIf(name -> !name.startsWith(RemoteFile.CLOUD));

            for (int i = 0; friends != null && i < friends.length(); i++) {
                JSONObject friend = friends.optJSONObject(i);
                JSONArray offers = friend.optJSONArray("offers");

                for (int j = 0; offers != null && j < offers.length(); j++) {
                    String name = "@" + friend.optString("name") + "/" + offers.optJSONObject(j).optString("name"), right = offers.optJSONObject(j).optString("right");
                    guests.put(name, new Place(name, right.equals("read"), 0, 0, 0, "", "", right, friend.optBoolean("online") ? "" : getString(R.string.friend_silent)));
                }
            }

            if (asked == generation && !isFinishing()) {
                then.run();
            }
        }, error -> {
            if (asked == generation && at != null) {
                say(error);
            }
        });
    }

    private void say(String text) {
        about = text;
        header.say(text);
    }

    private String specialTitle() {
        return getString(special == Special.TRASH ? R.string.trash : special == Special.LARGE ? R.string.large_files : R.string.duplicates);
    }

    private void learn(JSONArray found) {
        places.clear();

        for (int i = 0; i < found.length(); i++) {
            JSONObject p = found.optJSONObject(i);
            places.put(p.optString("name"), new Place(p.optString("name"), p.optBoolean("readOnly"), p.optLong("free"),
                    p.optLong("used"), p.optLong("total"), p.optString("path"), Disk.kind(this, p), "", ""));
        }
    }

    private void showPlaces(JSONArray found) {
        say("");
        shown.clear();
        List<Object> pinned = favourites.arranged(one -> one.file() != null && one.file().server().equals(server.id));

        if (!pinned.isEmpty()) {
            shown.add(getString(R.string.favourites));
            shown.addAll(pinned);
        }
        shown.add(getString(R.string.storage));

        for (int i = 0; i < found.length(); i++) {
            if (!found.optJSONObject(i).has("within")) { // it is in another one of the list
                shown.add(places.get(found.optJSONObject(i).optString("name")));
            }
        }

        Map<Boolean, List<Place>> kinds = guests.values().stream().collect(Collectors.partitioningBy(Place::cloud));

        if (!kinds.get(true).isEmpty()) {
            shown.add(getString(R.string.clouds));
            shown.addAll(kinds.get(true));
        }

        if (!kinds.get(false).isEmpty()) {
            shown.add(getString(R.string.friends));
            shown.addAll(kinds.get(false));
        }
        shown.add(getString(R.string.tools));
        shown.add(new Tool(R.drawable.gauge, R.string.storage_management, R.string.storage_about, StorageActivity.class));
        shown.add(new Tool(R.drawable.trash, R.string.trash, R.string.trash_about, null));
        shown.add(new Tool(R.drawable.cloud, R.string.clouds, R.string.clouds_about, CloudsActivity.class));
        shown.add(new Tool(R.drawable.friends, R.string.friends, R.string.friends_about, FriendsActivity.class));
    }

    private void showTrash(JSONArray all, int days) {
        long total = 0;
        shown.clear();

        for (int i = 0; i < all.length(); i++) {
            JSONObject t = all.optJSONObject(i);
            total += t.optLong("size");
            shown.add(new Trashed(t.optString("id"), t.optString("root"), t.optString("dir"), t.optString("name"), t.optBoolean("folder"), t.optLong("size"),
                    java.time.OffsetDateTime.parse(t.optString("at")).toInstant().toEpochMilli()));
        }
        say(shown.isEmpty() ? getString(R.string.trash_empty) : getString(R.string.trash_holds, size(total), days));
    }

    /** The large files, or those there twice: the server looks for them, and tells what it has so far. */
    private void scan(boolean fresh) {
        boolean large = special == Special.LARGE;
        this.<JSONObject>ask("scan", json("root", at.root(), "query", large ? "large" : "duplicates", "fresh", fresh), scan -> {
            shown.clear();

            if (large) {
                add(scan.optJSONArray("entries"));
            } else {
                JSONArray groups = scan.optJSONArray("duplicates");

                for (int i = 0; groups != null && i < groups.length(); i++) {
                    JSONArray group = groups.optJSONArray(i);
                    shown.add(getString(R.string.group_of, group.length(), size(group.optJSONObject(0).optLong("size"))));
                    add(group);
                }
            }
            boolean known = scan.optBoolean("done") || large && scan.optInt("left") > 0;

            if (!known) {
                say(StorageActivity.progress(this, scan));
                clock.postDelayed(rescan, 1500);
            } else if (shown.isEmpty()) {
                say(getString(large ? R.string.no_large : R.string.no_twice));
            } else {
                say(getString(large ? R.string.large_found : R.string.twice_found, size(scan.optLong(large ? "large" : "twice"))));
            }
        });
    }

    private void add(JSONArray entries) {
        for (int i = 0; entries != null && i < entries.length(); i++) {
            shown.add(RemoteFile.of(at, entries.optJSONObject(i)));
        }
    }

    /** Whether the list comes from several folders. */
    private boolean scattered() {
        return !query.isEmpty() || special == Special.LARGE || special == Special.DUPLICATES;
    }

    private void nextPage(int count) {
        more = false;
        boolean searching = !query.isEmpty(), first = loaded == 0;
        JSONObject request = json("root", at.root(), "dir", at.dir(), "sort", sort, "desc", descending, "offset", loaded, "limit", count,
                "query", query, "hidden", server.showsHidden());
        this.<JSONObject>ask(searching ? "search" : "browse", request, page -> {
            if (first) {
                shown.clear();
            }
            hiddenAllowed = searching ? hiddenAllowed : page.optBoolean("hidden");
            JSONArray entries = page.optJSONArray("entries");
            add(entries);
            loaded = shown.size();
            int total = page.optInt("total");
            more = !searching && entries.length() > 0 && loaded < total;
            String elements = getResources().getQuantityString(R.plurals.elements, total, total);

            if (page.optBoolean("more")) {
                say(getString(R.string.first_results, total));
            } else if (place().readOnly) {
                say(getString(R.string.count_read_only, elements));
            } else {
                say(place().total > 0 ? getString(R.string.count_free, elements, size(place().free)) : elements);
            }

            if (toOpen != null) {
                RemoteFile file = toOpen;
                toOpen = null;
                open(file);
            }

            if (selectingAll) {
                selectAll();
            }
        });
    }

    private String size(long bytes) {
        return Formatter.formatShortFileSize(this, bytes);
    }

    private String when(long time) {
        return DateUtils.formatDateTime(this, time,
                DateUtils.FORMAT_SHOW_DATE | DateUtils.FORMAT_SHOW_TIME | DateUtils.FORMAT_SHOW_YEAR | DateUtils.FORMAT_ABBREV_ALL);
    }

    // Tapping

    private void tap(Object item) {
        if (item instanceof Place chosen && chosen.cloud() && !chosen.silent.isEmpty()) {
            startActivity(new Intent(this, CloudsActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT)); // where it can be helped
        } else if (item instanceof Place chosen) {
            go(server.folder(chosen.name, ""));
        } else if (item instanceof Tool tool && tool.screen == null) {
            seeTrash();
        } else if (item instanceof Tool tool) {
            startActivity(new Intent(this, tool.screen).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
        } else if (item instanceof Trashed trashed) {
            new Sheet(this).head(trashed.folder ? R.drawable.folder : R.drawable.file, trashed.name, getString(R.string.trashed_from, trashed.dir.isEmpty() ? trashed.root : trashed.root + "/" + trashed.dir))
                    .tile(R.drawable.refresh, R.string.restore, () ->
                            change("restore", json("ids", new JSONArray(List.of(trashed.id))), R.string.restored))
                    .danger(R.drawable.trash, R.string.purge, () -> purge(List.of(trashed))).show();
        } else if (item instanceof RemoteFile file) {
            if (!selected.isEmpty()) {
                toggle(file);
            } else if (file.folder()) {
                go(file.inside());
            } else {
                open(file);
            }
        } else {
            favourites.tap(item);
        }
    }

    private void open(RemoteFile file) {
        if (file.partial()) {
            toast(getString(R.string.still_downloading));

            return;
        }

        switch (file.kind()) {
            case VIDEO, AUDIO -> startActivity(file.into(new Intent(this, PlayerActivity.class)));
            case IMAGE, TEXT -> startActivity(file.into(new Intent(this, ViewerActivity.class)));
            default -> fileMenu(file);
        }
    }

    private void toPhone(Collection<RemoteFile> files) {
        List<RemoteFile> plain = plain(files);

        if (plain.isEmpty()) {
            return;
        }
        long total = plain.stream().mapToLong(RemoteFile::size).sum();
        PhoneFolder.ask(this, title(plain) + " · " + size(total), () -> {
            PhoneTransfers.download(this, plain);
            toast(getString(R.string.saving));
        }, () -> { });
    }

    private List<RemoteFile> plain(Collection<RemoteFile> files) {
        List<RemoteFile> plain = files.stream().filter(file -> !file.folder() && !file.partial()).collect(Collectors.toList());

        if (plain.size() < files.size()) {
            toast(getString(R.string.folders_stay));
        }

        return plain;
    }

    // Selecting

    private void toggle(RemoteFile file) {
        if (!selected.remove(file)) {
            selected.add(file);
        }
        select();
    }

    private void clearSelection() {
        selected.clear();
        select();
    }

    /** All of the folder, the pages not loaded yet included. */
    private void selectAll() {
        selectingAll = more;

        if (more) {
            nextPage(MOST);

            return;
        }
        boolean spare = false; // of each file there several times, the oldest one is left out

        for (Object item : shown) {
            if (item instanceof RemoteFile file && !spare) {
                selected.add(file);
            }
            spare = special == Special.DUPLICATES && item instanceof String;
        }
        select();
    }

    /** The top of the screen, and the bar at the bottom: what to do with the selection, or what waits to be pasted. */
    private void select() {
        rows.notifyDataSetChanged();
        boolean selecting = !selected.isEmpty();
        header.actions.removeAllViews();
        header.back.setImageResource(selecting ? R.drawable.close : R.drawable.back);
        header.back.setContentDescription(getString(selecting ? R.string.cancel : R.string.go_back));

        if (selecting) {
            header.title.setText(getResources().getQuantityString(R.plurals.selected, selected.size(), selected.size()));
            header.action(R.drawable.select_all, selectAllLabel(), this::selectAll);
            long total = selected.stream().mapToLong(RemoteFile::size).sum();
            header.say(total == 0 ? about : size(total));
        } else {
            header.say(about);
            header.title.setText(special != Special.NONE ? specialTitle() : at == null ? getString(R.string.files)
                    : !query.isEmpty() ? getString(R.string.search_for, query) : !at.dir().isEmpty() ? at.name() : place() == null ? at.root() : place().label());

            if (special == Special.LARGE || special == Special.DUPLICATES) {
                header.action(R.drawable.select_all, selectAllLabel(), this::selectAll);
                header.action(R.drawable.refresh, R.string.reload, () -> {
                    say(getString(R.string.loading));
                    clock.removeCallbacks(rescan);
                    scan(true);
                });
            } else if (at != null || special == Special.TRASH) {
                if (special == Special.NONE) {
                    header.action(R.drawable.search, R.string.search, this::askSearch);
                }
                header.action(R.drawable.more, R.string.folder_menu, this::menu);
            }
        }

        if (navigation != null) {
            navigation.setVisibility(selecting ? View.GONE : View.VISIBLE);
        }

        bottom.removeAllViews();
        boolean pasting = !selecting && canPaste() && special == Special.NONE && query.isEmpty();
        bottom.setVisibility(selecting || pasting ? View.VISIBLE : View.GONE);
        bottom.setBackground(Ui.rounded(this, Look.color(this, pasting ? R.attr.look_tint : R.attr.look_raised), Ui.dp(this, 22)));

        if (pasting) {
            bottom.setPadding(Ui.dp(this, 18), Ui.dp(this, 7), Ui.dp(this, 7), Ui.dp(this, 7));
            bottom.addView(Ui.text(this, getResources().getQuantityString(clipboard.cut ? R.plurals.cut_count : R.plurals.copied_count,
                    clipboard.count, clipboard.count), 15, R.attr.look_text, 600), new LinearLayout.LayoutParams(0, -2, 1));
            bottom.addView(Ui.button(this, R.drawable.close, R.string.cancel, view -> {
                clipboard = null;
                select();
            }));
            TextView paste = Ui.primary(this, R.string.paste, this::paste);
            paste.setMinHeight(Ui.dp(this, 44));
            bottom.addView(paste);
        } else if (selecting) {
            bottom.setPadding(Ui.dp(this, 6), Ui.dp(this, 6), Ui.dp(this, 6), Ui.dp(this, 6));
            tool(R.drawable.copy, R.string.copy, () -> take(selected, false));

            if (canMove()) {
                tool(R.drawable.cut, R.string.cut, () -> take(selected, true));
            }
            tool(R.drawable.share, R.string.share, () -> share(new ArrayList<>(selected)));

            if (canChange()) {
                tool(R.drawable.trash, R.string.delete, () -> trash(selected));
            }
            tool(R.drawable.more, R.string.more_actions, this::selectionMenu);
        }
    }

    private int selectAllLabel() {
        return special == Special.DUPLICATES ? R.string.select_copies : R.string.select_all;
    }

    private void tool(int icon, int label, Runnable action) {
        LinearLayout tool = Ui.column(this);
        tool.setGravity(Gravity.CENTER);
        tool.setMinimumHeight(Ui.dp(this, 58));
        tool.setBackground(Ui.rounded(this, 0, Ui.dp(this, 16)));
        tool.setAccessibilityDelegate(Ui.asButton);
        tool.addView(Ui.icon(this, icon, R.attr.look_text, 27));
        TextView name = Ui.text(this, getString(label), 11.5f, R.attr.look_text, 600);
        name.setSingleLine();
        name.setGravity(Gravity.CENTER);
        tool.addView(name);
        tool.setOnClickListener(view -> action.run());
        bottom.addView(tool, new LinearLayout.LayoutParams(0, -2, 1));
    }

    private static JSONArray items(Collection<RemoteFile> files) {
        JSONArray items = new JSONArray();

        for (RemoteFile file : files) {
            items.put(json("dir", file.dir(), "name", file.name()));
        }

        return items;
    }

    // What can be done

    private void take(Collection<RemoteFile> files, boolean cut) {
        clipboard = new Clipboard(at.root(), items(files), files.size(), cut);
        clearSelection();

        if (!canPaste()) {
            toast(getString(R.string.paste_elsewhere));
        }
    }

    private void paste() {
        Clipboard taken = clipboard;
        change(taken.cut ? "move" : "copy", json("root", taken.root, "items", taken.items, "toRoot", at.root(), "toDir", at.dir()),
                taken.cut ? R.string.moved : R.string.copied);

        if (taken.cut) {
            clipboard = null; // what was cut is no longer where it was
        }
    }

    /** A copy beside each original. */
    private void duplicate(Collection<RemoteFile> files) {
        Map<String, List<RemoteFile>> byFolder = files.stream().collect(Collectors.groupingBy(RemoteFile::dir)); // a search finds several
        byFolder.forEach((dir, some) -> change("copy", json("root", at.root(), "items", items(some), "toRoot", at.root(), "toDir", dir), R.string.copied));
    }

    private void trash(Collection<RemoteFile> files) {
        Place place = place(); // null while ours are on their way again, after a change
        boolean forGood = place != null && place.right.equals("erase");
        JSONObject request = json("root", at.root(), "items", items(files), "sure", forGood);

        if (forGood) {
            Sheet.confirm(this, getString(R.string.purge_question), getString(R.string.cloud_erase_sure, getResources().getQuantityString(R.plurals.elements, files.size(), files.size())), R.string.delete,
                    () -> change("trash", request, R.string.cloud_erased));
        } else {
            change("trash", request, place != null && place.cloud() ? R.string.cloud_trashed : R.string.trashed);
        }
    }

    /** Runs an operation on several items and says how it went. */
    private void change(String op, JSONObject request, int success) {
        CodeDialog.<JSONObject>call(this, server, op, request, outcome -> {
            JSONArray failed = outcome.optJSONArray("failed"), jobs = outcome.optJSONArray("jobs");

            for (int i = 0; i < jobs.length(); i++) {
                begun(jobs.optString(i));
            }

            if (isFinishing()) {
                return;
            }

            if (failed.length() > 0) {
                Sheet.say(this, getString(R.string.not_all), String.join("\n", Server.strings(failed)));
            } else {
                toast(getString(jobs.length() > 0 ? R.string.copying : success));
            }
            places.clear(); // the space left has changed
            refreshQuietly();
        }, this::toast);
    }

    /** The server is at work: the notification tells how far it is, and this list shows the result. */
    private void begun(String job) {
        DownloadWatcher.watch(this, server, job);
        followed.add(job);
        clock.removeCallbacks(follow);
        clock.postDelayed(follow, 700);
    }

    private void follow() {
        clock.removeCallbacks(follow);
        server.<JSONArray>call("jobs", json(), jobs -> {
            int before = followed.size();
            Set<String> going = new HashSet<>();

            for (int i = 0; i < jobs.length(); i++) {
                JSONObject job = jobs.optJSONObject(i);

                if (Set.of("running", "queued").contains(job.optString("state"))) {
                    going.add(job.optString("id"));
                }
            }
            followed.retainAll(going);

            if (followed.size() < before && !isFinishing() && selected.isEmpty()) {
                places.clear();
                refreshQuietly();
            }

            if (visible && !followed.isEmpty()) {
                clock.postDelayed(follow, 2000);
            }
        }, error -> {
            if (visible) {
                clock.postDelayed(follow, 5000);
            }
        });
    }

    private void share(List<RemoteFile> files) {
        List<RemoteFile> plain = plain(files);
        clearSelection();

        if (!plain.isEmpty()) {
            OpenWith.share(this, server, plain);
        }
    }

    private void compress(Collection<RemoteFile> files) {
        List<RemoteFile> all = new ArrayList<>(files);
        String name = (all.size() == 1 ? all.get(0).folder() ? all.get(0).name() : all.get(0).stem()
                : at.dir().isEmpty() ? at.root() : at.name()) + ".zip";
        String root = at.root();
        Sheet.ask(this, R.string.compress, getString(R.string.compress_about), name, R.string.create, typed -> into(R.string.where_zip, folder ->
                CodeDialog.<JSONObject>call(this, server, "compress",
                        json("root", root, "items", items(all), "toRoot", folder.root(), "toDir", folder.dir(), "to", typed, "hidden", server.showsHidden()),
                        job -> {
                            begun(job.optString("id"));
                            toast(getString(R.string.compressing));
                            clearSelection();
                        }, this::toast)));
    }

    /** A program of Windows often needs what is around it. An AppImage has all that it needs in it. */
    private void addApp(RemoteFile file) {
        if (file.dir().isEmpty() || !file.extension().equals("exe")) {
            addApp(file, false);

            return;
        }
        new Sheet(this).head(R.drawable.pc, getString(R.string.app_add), file.name())
                .choice(R.drawable.folder, getString(R.string.app_whole), getString(R.string.app_whole_about, wholeFolder(file.dir())), false, () -> addApp(file, true))
                .choice(R.drawable.file, getString(R.string.app_alone), getString(R.string.app_alone_about), false, () -> addApp(file, false))
                .show();
    }

    /** The name of what the server copies with a program of this folder. One that only holds programs is a part of the folder above: see wholeFolder in server/apps.go. */
    static String wholeFolder(String dir) {
        String whole = dir.replaceFirst("(?i)(/(bin|binaries|win32|win64|x86|x64))+\\z", "");

        return whole.substring(whole.lastIndexOf('/') + 1);
    }

    private void addApp(RemoteFile file, boolean whole) {
        CodeDialog.<JSONObject>call(this, server, "addapp", json("root", file.root(), "dir", file.dir(), "name", file.name(), "whole", whole), job -> {
            begun(job.optString("id"));
            toast(getString(R.string.app_adding));
        }, error -> Sheet.say(this, getString(R.string.app_add), error));
    }

    /** The folder on screen, or another one when it cannot be written to. */
    private void into(int question, Consumer<Server.Folder> action) {
        if (canChange() && ours()) {
            action.accept(at);
        } else {
            new FolderPicker(this, server, action).asking(question).showRoots();
        }
    }

    private void extract(RemoteFile file, Server.Folder to, String password) {
        JSONObject request = file.json();

        try {
            request.put("toRoot", to.root()).put("toDir", to.dir()).put("password", password);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        toast(getString(R.string.extracting));
        CodeDialog.<JSONObject>attempt(this, server, "extract", request, job -> begun(job.optString("id")), failure -> {
            if (!failure.secret()) {
                if (!isFinishing()) {
                    Sheet.say(this, getString(R.string.not_extracted), failure.message());
                }

                return;
            }
            EditText field = Ui.field(this, "", getString(R.string.password));
            field.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            field.setTypeface(Look.font(this, R.attr.look_body, 500)); // Android changed it for a password
            new Sheet(this).head(R.drawable.key, file.name(), password.isEmpty() ? getString(R.string.archive_locked) : failure.message()).add(field, 4)
                    .buttons(R.string.extract, () -> extract(file, to, field.getText().toString()), R.string.cancel).type(field).show();
        });
    }

    /** From the place of the file: by the time it is asked for, the screen may be elsewhere, and the places on their way again. */
    private String hostPath(RemoteFile file) {
        Place place = places.get(file.root());
        String base = place != null && !place.path.isEmpty() ? place.path : file.away() ? RemoteFile.called(file.root()) : "/" + file.root();

        return file.path().isEmpty() ? base : base + "/" + file.path();
    }

    private void copyPath(Collection<RemoteFile> files) {
        String paths = files.stream().map(this::hostPath).collect(Collectors.joining("\n"));
        getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", paths));
        toast(getString(R.string.path_copied, paths));
        clearSelection();
    }

    /** In this folder, as the machine itself calls it. */
    private void terminal(RemoteFile folder) {
        TerminalActivity.open(this, server, hostPath(folder));
    }

    private void pin(RemoteFile file) {
        boolean kept = !shortcuts.has(file);
        shortcuts.set(file, kept);
        toast(getString(kept ? R.string.pinned : R.string.unpinned));
    }

    private void downloadHere(Server.Folder folder) {
        server.setLastFolder(folder);
        toast(getString(R.string.downloads_go, folder.label(this)));
    }

    private void protect(Server.Folder folder, boolean locked) {
        CodeDialog.call(this, server, locked ? "unprotect" : "protect", folder.json(), done -> refreshQuietly(), this::toast);
    }

    private void rename(RemoteFile file) {
        Sheet.ask(this, R.string.rename, "", file.name(), R.string.rename, name -> {
            JSONObject request = file.json();

            try {
                request.put("to", name);
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
            CodeDialog.call(this, server, "rename", request, done -> refreshQuietly(), this::toast);
        });
    }

    private void properties(List<RemoteFile> files) {
        RemoteFile one = files.size() == 1 ? files.get(0) : null;
        Sheet sheet = new Sheet(this).head(one == null ? R.drawable.select : one.icon(), title(files), getString(R.string.properties));
        sheet.text(getString(R.string.counting));
        boolean whole = one != null && one.path().isEmpty(); // a place itself has no name
        JSONObject request = whole ? json("root", at.root(), "dir", "") : json("root", at.root(), "items", items(files));
        CodeDialog.<JSONObject>call(this, server, "info", request, about -> {
            sheet.clear();
            boolean folder = one == null || about.optBoolean("folder");

            if (one != null) {
                sheet.fact(R.string.fact_kind, folder ? getString(R.string.kind_folder)
                        : one.extension().isEmpty() ? getString(R.string.kind_file) : getString(R.string.kind_file_of, one.extension().toUpperCase()));
            }
            long bytes = about.optLong("size");
            String counted = getString(R.string.exact_size, size(bytes), String.format("%,d", bytes));
            sheet.fact(R.string.fact_size, about.optBoolean("more") ? getString(R.string.at_least, counted) : counted);

            if (folder) {
                sheet.fact(R.string.fact_content,
                        getResources().getQuantityString(R.plurals.files_count, about.optInt("files"), about.optInt("files")) + ", "
                                + getResources().getQuantityString(R.plurals.folders_count, about.optInt("folders"), about.optInt("folders")));
            }

            if (about.has("modified")) {
                sheet.fact(R.string.fact_modified,
                        when(java.time.OffsetDateTime.parse(about.optString("modified")).toInstant().toEpochMilli()));
            }

            if (one != null) {
                sheet.fact(R.string.fact_path, hostPath(one));
            }

            if (about.has("link")) {
                sheet.fact(R.string.fact_link, about.optString("link"));
            }

            if (about.has("mode")) {
                sheet.fact(R.string.fact_rights, about.optString("mode"));
            }
        }, error -> {
            sheet.clear();
            sheet.text(error);
        });

        if (one != null) {
            sheet.buttons(R.string.copy_path, () -> copyPath(files), R.string.close);
        } else {
            sheet.buttons(R.string.close, () -> { }, 0);
        }
        sheet.show();
    }

    private String title(List<RemoteFile> files) {
        if (files.size() > 1) {
            return getResources().getQuantityString(R.plurals.selected, files.size(), files.size());
        }

        return files.get(0).label();
    }

    // Menus

    /** Everything one file can do, behind its three dots. */
    private void fileMenu(RemoteFile file) {
        List<RemoteFile> alone = List.of(file);
        boolean change = canChange(), viewable = file.folder() || file.kind() != RemoteFile.Kind.OTHER;
        Sheet sheet = new Sheet(this).head(file.icon(), file.name(), file.folder() ? when(file.modified()) : size(file.size()) + " · " + when(file.modified()));

        sheet.section(file.folder() ? R.string.section_folder : R.string.open);

        if (viewable) {
            sheet.tile(R.drawable.open, R.string.open, () -> tap(file));
        }

        if (file.archive() && ours()) {
            sheet.tile(R.drawable.extract, R.string.extract, () -> into(R.string.where_extract, folder -> extract(file, folder, "")));
        }

        if (file.program()) {
            sheet.tile(R.drawable.pc, R.string.app_add, () -> addApp(file));
        }

        if (file.folder() && change && ours()) {
            sheet.tile(R.drawable.folder_down, R.string.download_here, () -> downloadHere(file.inside()));
            sheet.tile(file.locked() ? R.drawable.unlock : R.drawable.lock, file.locked() ? R.string.unprotect : R.string.protect,
                    () -> protect(file.inside(), file.locked()));
        } else if (!file.folder()) {
            sheet.tile(R.drawable.apps, R.string.open_with, () -> OpenWith.open(this, server, file));
        }

        if (place() != null && !place().path.isEmpty()) {
            sheet.tile(R.drawable.terminal, R.string.open_terminal, () -> terminal(file.folder() ? file : at.asFile()));
        }

        if (scattered()) {
            sheet.tile(R.drawable.folder, R.string.show_in_folder, () -> go(new Server.Folder(file.server(), file.root(), file.dir())));
        }

        sheet.section(R.string.section_arrange);
        sheet.tile(R.drawable.copy, R.string.copy, () -> take(alone, false));

        if (canMove()) {
            sheet.tile(R.drawable.cut, R.string.cut, () -> take(alone, true));
        }

        if (change) {
            sheet.tile(R.drawable.edit, R.string.rename, () -> rename(file));
        }

        if (canMove()) {
            sheet.tile(R.drawable.duplicate, R.string.duplicate, () -> duplicate(alone));
        }

        if (ours()) {
            sheet.tile(R.drawable.archive, R.string.compress, () -> compress(alone));
        }

        sheet.section(R.string.section_send);

        if (!file.folder()) {
            sheet.tile(R.drawable.share, R.string.share, () -> share(alone));
            sheet.tile(R.drawable.phone, R.string.to_phone, () -> toPhone(alone));
        }

        if (ours()) {
            sheet.tile(R.drawable.link, R.string.copy_path, () -> copyPath(alone));
        }

        sheet.section(R.string.section_more);
        pinTile(sheet, file);
        sheet.tile(R.drawable.select, R.string.select, () -> toggle(file));
        sheet.tile(R.drawable.info, R.string.properties, () -> properties(alone));

        if (change) {
            sheet.danger(R.drawable.trash, R.string.delete, () -> trash(alone));
        }
        sheet.show();
    }

    private void pinTile(Sheet sheet, RemoteFile file) {
        boolean kept = shortcuts.has(file);
        sheet.tile(kept ? R.drawable.pin_off : R.drawable.pin, kept ? R.string.unpin : R.string.pin, () -> pin(file));
    }

    /** The same for several. */
    private void selectionMenu() {
        List<RemoteFile> files = new ArrayList<>(selected);
        long total = files.stream().mapToLong(RemoteFile::size).sum();
        Sheet sheet = new Sheet(this).head(files.size() == 1 ? files.get(0).icon() : R.drawable.select, title(files), total == 0 ? "" : size(total));
        sheet.section(R.string.section_arrange);
        sheet.tile(R.drawable.copy, R.string.copy, () -> take(files, false));

        if (canMove()) {
            sheet.tile(R.drawable.cut, R.string.cut, () -> take(files, true));
            sheet.tile(R.drawable.duplicate, R.string.duplicate, () -> duplicate(files));
        }

        if (ours()) {
            sheet.tile(R.drawable.archive, R.string.compress, () -> compress(files));
        }
        sheet.section(R.string.section_send);
        sheet.tile(R.drawable.share, R.string.share, () -> share(files));
        sheet.tile(R.drawable.phone, R.string.to_phone, () -> {
            toPhone(files);
            clearSelection();
        });

        if (ours()) {
            sheet.tile(R.drawable.link, R.string.copy_path, () -> copyPath(files));
        }
        sheet.section(R.string.section_more);
        sheet.tile(R.drawable.select_all, selectAllLabel(), this::selectAll);
        sheet.tile(R.drawable.info, R.string.properties, () -> properties(files));

        if (canChange()) {
            sheet.danger(R.drawable.trash, R.string.delete, () -> trash(files));
        }
        sheet.show();
    }

    private void seeTrash() {
        special = Special.TRASH;
        query = "";
        refresh();
    }

    /** What the folder on screen can do. */
    private void menu() {
        if (special == Special.TRASH) {
            List<Trashed> all = shown.stream().filter(Trashed.class::isInstance).map(Trashed.class::cast).collect(Collectors.toList());
            Sheet sheet = new Sheet(this).head(R.drawable.trash, getString(R.string.trash), header.detail.getText());
            sheet.tile(R.drawable.refresh, R.string.reload, this::refresh);

            if (!all.isEmpty()) {
                sheet.danger(R.drawable.trash, R.string.empty_trash, () -> purge(all));
            }
            sheet.show();

            return;
        }
        RemoteFile here = at.asFile();
        Sheet sheet = new Sheet(this).head(R.drawable.folder, here.label(), header.detail.getText());

        if (canAdd()) {
            sheet.section(R.string.section_add);
            sheet.tile(R.drawable.new_folder, R.string.make_folder, () -> Sheet.ask(this, R.string.make_folder, "", "", R.string.create, name ->
                    CodeDialog.call(this, server, "mkdir", at.child(name).json(), done -> refreshQuietly(), this::toast)));
            sheet.tile(R.drawable.upload, R.string.send_here, () -> startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT)
                    .addCategory(Intent.CATEGORY_OPENABLE).setType("*/*").putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), UPLOAD));

            if (ours()) {
                sheet.tile(R.drawable.folder_down, R.string.download_here, () -> downloadHere(at));
                sheet.tile(R.drawable.trash, R.string.trash, this::seeTrash);
            }
        }
        sheet.section(R.string.section_show);
        order(sheet, "name", R.string.sort_name, false);
        order(sheet, "date", R.string.sort_date, true);
        order(sheet, "size", R.string.sort_size, true);

        if (ours() && hiddenAllowed && server.showsHidden()) {
            sheet.chosen(R.drawable.eye, R.string.hidden_files, () -> showHidden(false));
        } else if (ours()) {
            sheet.tile(R.drawable.eye, R.string.hidden_files, () -> {
                if (hiddenAllowed) {
                    showHidden(true);
                } else {
                    Sheet.say(this, getString(R.string.hidden_files), getString(R.string.hidden_how));
                }
            });
        }

        sheet.section(R.string.section_folder);
        pinTile(sheet, here);
        sheet.tile(R.drawable.select_all, R.string.select_all, this::selectAll);

        if (ours()) {
            sheet.tile(R.drawable.link, R.string.copy_path, () -> copyPath(List.of(here)));
        }
        sheet.tile(R.drawable.info, R.string.properties, () -> properties(List.of(here)));

        if (place() != null && !place().path.isEmpty()) {
            sheet.tile(R.drawable.terminal, R.string.open_terminal, () -> terminal(here));
        }
        sheet.tile(R.drawable.refresh, R.string.reload, this::refresh);
        sheet.show();
    }

    private void showHidden(boolean on) {
        server.keep("hidden", on ? "on" : "");
        toast(getString(on ? R.string.hidden_shown : R.string.hidden_not_shown));
        refresh();
    }

    /** The same order again reverses it. */
    private void order(Sheet sheet, String by, int label, boolean firstDescending) {
        boolean on = sort.equals(by);
        Runnable sortBy = () -> {
            descending = on ? !descending : firstDescending;
            sort = by;
            refresh();
        };

        if (on) {
            sheet.chosen(descending ? R.drawable.sort_down : R.drawable.sort_up, label, sortBy);
        } else {
            sheet.tile(firstDescending ? R.drawable.sort_down : R.drawable.sort_up, label, sortBy);
        }
    }

    private void askSearch() {
        Sheet.ask(this, R.string.search, getString(R.string.search_in, at.label(this)), query, R.string.search, text -> {
            query = text;
            refresh();
        });
    }

    private void purge(List<Trashed> all) {
        JSONArray ids = new JSONArray();
        long total = 0;

        for (Trashed one : all) {
            ids.put(one.id);
            total += one.size;
        }
        Sheet.confirm(this, getString(R.string.purge_question),
                getString(R.string.purge_sure, getResources().getQuantityString(R.plurals.elements, all.size(), all.size()), size(total)),
                R.string.delete, () -> change("purge", json("ids", ids), R.string.purged));
    }

    @Override
    protected void onActivityResult(int request, int outcome, Intent data) {
        super.onActivityResult(request, outcome, data);

        if (request != UPLOAD || outcome != RESULT_OK || data == null || at == null) {
            return;
        }
        List<Uri> uris = new ArrayList<>();

        if (data.getClipData() != null) {
            for (int i = 0; i < data.getClipData().getItemCount(); i++) {
                uris.add(data.getClipData().getItemAt(i).getUri());
            }
        } else if (data.getData() != null) {
            uris.add(data.getData());
        }
        PhoneTransfers.upload(this, uris, at);
        toast(getResources().getQuantityString(R.plurals.sending, uris.size(), uris.size()));
    }

    private void toast(String message) {
        Toast.makeText(this, message, Toast.LENGTH_LONG).show();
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
        public int getViewTypeCount() {
            return 2;
        }

        @Override
        public int getItemViewType(int i) {
            return shown.get(i) instanceof String ? 1 : 0;
        }

        @Override
        public boolean areAllItemsEnabled() {
            return false;
        }

        @Override
        public boolean isEnabled(int i) {
            return !(shown.get(i) instanceof String);
        }

        @Override
        public View getView(int i, View reused, ViewGroup parent) {
            FilesActivity here = FilesActivity.this;
            Object item = shown.get(i);

            if (item instanceof String heading) {
                TextView text = Ui.text(here, heading, 13.5f, R.attr.look_accent, 700);
                text.setAccessibilityHeading(true);
                text.setPadding(Ui.dp(here, 20), Ui.dp(here, i == 0 ? 4 : 16), Ui.dp(here, 20), Ui.dp(here, 4));

                return text;
            }
            Ui.Row row = reused instanceof Ui.Row again ? again : new Ui.Row(here);
            View end = null;

            if (item instanceof Place p && p.cloud()) {
                CloudsActivity.fill(row, p.label(), p.used, p.total, p.silent);
            } else if (item instanceof Place p && !p.right.isEmpty()) {
                row.fill(R.drawable.friends, p.label(), p.friend() + " · " + (p.silent.isEmpty() ? getString(FriendActivity.right(p.right)) : p.silent));
                end = Ui.chevron(here);
            } else if (item instanceof Place p) {
                if (p.readOnly || p.total == 0) {
                    row.fill(R.drawable.disk, p.name, (p.kind.isEmpty() ? "" : p.kind + " · ") + getString(R.string.read_only)).end(null);
                } else {
                    Disk.fill(row, p.name, p.kind, p.used, p.total);
                }
            } else if (item instanceof Tool tool) {
                row.fill(tool.icon, getString(tool.title), getString(tool.about));
                end = Ui.chevron(here);
            } else if (item instanceof Trashed t) {
                row.fill(t.folder ? R.drawable.folder : R.drawable.file, t.name, getString(R.string.trashed_when, t.root, size(t.size), when(t.at)));
            } else if (!(item instanceof RemoteFile)) {
                favourites.fill(row, item);
            } else {
                RemoteFile file = (RemoteFile) item;
                String detail = file.locked() ? getString(R.string.protected_folder)
                        : file.folder() ? when(file.modified()) : size(file.size()) + " · " + when(file.modified());

                if (scattered()) {
                    detail = (file.dir().isEmpty() ? RemoteFile.called(file.root()) : "/" + file.dir()) + " · " + detail;
                }
                row.fill(selected.contains(file) ? R.drawable.check : file.icon(), file.name(), detail);
                row.icon.setAlpha(file.name().startsWith(".") && !selected.contains(file) ? 0.45f : 1);

                if (selected.isEmpty()) {
                    end = Ui.button(here, R.drawable.more, R.string.file_menu, view -> fileMenu(file));
                }
            }

            if (end != null || item instanceof Trashed || item instanceof RemoteFile) {
                row.end(end);
            }
            row.setDescendantFocusability(ViewGroup.FOCUS_BLOCK_DESCENDANTS); // or the row itself could not be tapped
            row.setBackgroundColor(item instanceof RemoteFile file && selected.contains(file) ? Look.color(here, R.attr.look_tint) : 0);

            return row;
        }
    }
}
