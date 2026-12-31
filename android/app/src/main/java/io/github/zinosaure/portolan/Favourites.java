package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.Uri;
import android.view.View;
import android.widget.ImageView;
import android.widget.LinearLayout;

import java.text.Collator;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.function.Predicate;

/**
 * What one keeps at hand, on this phone only: folders and files of the servers, then pages of the browser. Each can have a name of its own, and be put with
 * others in a folder, which opens where it is.
 */
final class Favourites {
    /** A file, or else the address of a page. Group: the folder it is in, or nothing. */
    record One(RemoteFile file, String url, String name, String group) {
    }

    record Group(String name, int count, boolean open) {
    }

    private final Activity activity;
    private final Shortcuts shortcuts;
    private final Library library;
    private final Favicons icons;
    private final SharedPreferences saved;
    private final Runnable changed;

    /** Changed: to draw them again. */
    Favourites(Activity activity, Library library, Favicons icons, Runnable changed) {
        this.activity = activity;
        this.library = library;
        this.icons = icons;
        this.changed = changed;
        shortcuts = new Shortcuts(activity);
        saved = activity.getSharedPreferences("favourites", Context.MODE_PRIVATE);
    }

    private List<One> all() {
        List<One> all = new ArrayList<>();

        for (Shortcuts.Pin pin : shortcuts.all()) {
            all.add(new One(pin.file(), "", pin.called().isEmpty() ? pin.file().label() : pin.called(), pin.group()));
        }

        for (Library.Page page : library.all(Library.BOOKMARKS)) {
            all.add(new One(null, page.url(), page.title().isEmpty() ? host(page.url()) : page.title(), page.folder()));
        }

        return all;
    }

    private static String host(String url) {
        String host = Uri.parse(url).getHost();

        return host == null ? url : host.replaceFirst("^www\\.", "");
    }

    /** By folder, those that are in none first, under no name. */
    Map<String, List<One>> grouped(Predicate<One> wanted) {
        Collator names = Collator.getInstance();
        Map<String, List<One>> groups = new TreeMap<>(((Comparator<String>) names::compare).thenComparing(Comparator.naturalOrder()));

        for (One one : all()) {
            if (wanted.test(one)) {
                groups.computeIfAbsent(one.group, name -> new ArrayList<>()).add(one);
            }
        }

        return groups;
    }

    /** As a list shows them: the folders, each with what it holds when it is open, then the rest. */
    List<Object> arranged(Predicate<One> wanted) {
        Map<String, List<One>> groups = grouped(wanted);
        List<One> rest = groups.remove("");
        List<Object> arranged = new ArrayList<>();
        Set<String> open = open();
        groups.forEach((name, inside) -> {
            arranged.add(new Group(name, inside.size(), open.contains(name)));

            if (open.contains(name)) {
                arranged.addAll(inside);
            }
        });

        if (rest != null) {
            arranged.addAll(rest);
        }

        return arranged;
    }

    /** The folders that are open, which one may change. */
    private Set<String> open() {
        return new HashSet<>(saved.getStringSet("open", Set.of()));
    }

    // What a row says, and what a tap does

    Ui.Row fill(Ui.Row row, Object item) {
        if (item instanceof Group group) {
            ImageView arrow = Ui.icon(activity, group.open ? R.drawable.up : R.drawable.down, R.attr.look_muted, 20);
            arrow.setContentDescription(activity.getString(group.open ? R.string.folder_open : R.string.folder_closed));
            LinearLayout end = Ui.line(activity);
            end.addView(arrow);
            end.addView(dots(() -> menu(group)));

            return row.fill(R.drawable.folder, group.name, activity.getResources().getQuantityString(R.plurals.favourites_count, group.count, group.count)).end(end);
        }
        One one = (One) item;
        row.fill(icon(one), one.name, where(one)).end(dots(() -> menu(one)));

        if (one.file == null) {
            row.picture(icons.of(one.url));
        }

        return one.group.isEmpty() ? row : row.inside();
    }

    private View dots(Runnable menu) {
        return Ui.button(activity, R.drawable.more, R.string.favourite_menu, view -> menu.run());
    }

    private static int icon(One one) {
        return one.file == null ? R.drawable.globe : one.file.icon();
    }

    /** With its server, when that is not the one the screens show. */
    private String where(One one) {
        return one.file == null ? host(one.url) : new Server.Folder(one.file.server(), one.file.root(), one.file.dir()).label(activity);
    }

    void tap(Object item) {
        if (item instanceof Group group) {
            Set<String> open = open();

            if (!open.remove(group.name)) {
                open.add(group.name);
            }
            saved.edit().putStringSet("open", open).apply();
            changed.run();
        } else if (((One) item).file != null) {
            FilesActivity.open(activity, ((One) item).file);
        } else {
            activity.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(((One) item).url), activity, MainActivity.class));
        }
    }

    // What can be done with them

    void menu(One one) {
        new Sheet(activity).head(icon(one), one.name, one.file == null ? one.url : where(one))
                .item(R.drawable.open, R.string.open, () -> tap(one))
                .item(R.drawable.edit, R.string.rename, () -> Sheet.ask(activity, R.string.rename, where(one), one.name, R.string.rename, name -> {
                    write(one, name, one.group);
                    changed.run();
                }))
                .item(R.drawable.folder, R.string.favourite_put, () -> put(one))
                .item(R.drawable.trash, R.string.unpin, () -> {
                    if (one.file == null) {
                        library.remove(Library.BOOKMARKS, one.url);
                    } else {
                        shortcuts.set(one.file, false);
                    }
                    changed.run();
                }).show();
    }

    private void menu(Group group) {
        String favourites = activity.getString(R.string.favourites);
        new Sheet(activity).head(R.drawable.folder, group.name, favourites)
                .item(R.drawable.edit, R.string.rename, () -> Sheet.ask(activity, R.string.rename, favourites, group.name, R.string.rename, name -> regroup(group, name)))
                .item(R.drawable.trash, R.string.favourite_ungroup, () -> regroup(group, "")).show();
    }

    /** Another name for a folder, or none: what it holds is then with the rest again. */
    private void regroup(Group group, String to) {
        for (One one : grouped(any -> true).getOrDefault(group.name, List.of())) {
            write(one, one.name, to);
        }
        Set<String> open = open();

        if (open.remove(group.name)) {
            open.add(to);
        }
        saved.edit().putStringSet("open", open).apply();
        changed.run();
    }

    /** Into one of the folders there are, into a new one, or out of the one it is in. */
    private void put(One one) {
        Set<String> names = grouped(any -> true).keySet();
        names.remove("");
        Runnable create = () -> Sheet.ask(activity, R.string.make_folder, one.name, "", R.string.create,
                typed -> put(one, names.stream().filter(typed::equalsIgnoreCase).findFirst().orElse(typed)));

        if (names.isEmpty()) {
            create.run();

            return;
        }
        Sheet sheet = new Sheet(activity).head(R.drawable.folder, activity.getString(R.string.favourite_put), one.name);

        for (String name : names) {
            sheet.choice(R.drawable.folder, name, "", name.equals(one.group), () -> put(one, name));
        }

        if (!one.group.isEmpty()) {
            sheet.choice(R.drawable.close, activity.getString(R.string.favourite_out), "", false, () -> put(one, ""));
        }
        sheet.choice(R.drawable.new_folder, activity.getString(R.string.make_folder), "", false, create).show();
    }

    private void put(One one, String group) {
        write(one, one.name, group);
        Set<String> open = open();
        open.add(group); // one sees where it went
        saved.edit().putStringSet("open", open).apply();
        changed.run();
    }

    private void write(One one, String name, String group) {
        if (one.file == null) {
            library.arrange(one.url, name, group);
        } else {
            shortcuts.arrange(one.file, name.equals(one.file.label()) ? "" : name, group);
        }
    }
}
