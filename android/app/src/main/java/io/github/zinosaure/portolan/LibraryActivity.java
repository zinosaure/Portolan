package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.view.View;

import org.mozilla.geckoview.StorageController;

import java.util.ArrayList;
import java.util.List;
import java.util.stream.Collectors;

/** Bookmarks or history. */
public final class LibraryActivity extends ListScreen {
    private Browser browser;
    private Favourites favourites;
    private String table;

    static Intent of(Context context, String table) {
        return new Intent(context, LibraryActivity.class).putExtra("table", table);
    }

    @Override
    protected void onCreate(Bundle state) {
        browser = Browser.get(this);
        favourites = new Favourites(this, browser.library, browser.favicons, this::refresh);
        table = getIntent().getStringExtra("table");
        super.onCreate(state);
    }

    @Override
    View top() {
        boolean history = Library.HISTORY.equals(table);
        Ui.Header header = new Ui.Header(this, getString(history ? R.string.history : R.string.bookmarks))
                .action(R.drawable.search, R.string.search, () -> search(true));

        return history ? header.action(R.drawable.broom, R.string.clear_data, () -> clear(this, browser, this::refresh)) : header;
    }

    @Override
    List<Entry> load() {
        if (Library.HISTORY.equals(table)) {
            return browser.library.all(table).stream().map(page -> entry(page.title(), page.url(), () -> browser.library.remove(table, page.url()), null))
                    .collect(Collectors.toList());
        }
        List<Entry> entries = new ArrayList<>();
        favourites.grouped(one -> one.file() == null).forEach((folder, pages) -> {
            if (!folder.isEmpty()) {
                entries.add(Entry.heading(folder));
            }
            pages.forEach(page -> entries.add(entry(page.name(), page.url(), null, () -> favourites.menu(page))));
        });

        return entries;
    }

    private Entry entry(String title, String url, Runnable remove, Runnable menu) {
        return new Entry(R.drawable.globe, browser.favicons.of(url), title, url, false, () -> {
            browser.open(url, false);
            finish();
        }, remove, menu);
    }

    static void clear(Activity activity, Browser browser, Runnable after) {
        new Sheet(activity).head(R.drawable.broom, activity.getString(R.string.clear_data), "")
                .choice(R.drawable.history, activity.getString(R.string.clear_history), activity.getString(R.string.clear_history_about), false, () -> {
                    browser.library.clearHistory();
                    browser.forgetClosed();
                    after.run();
                })
                .choice(R.drawable.globe, activity.getString(R.string.clear_all), activity.getString(R.string.clear_all_about), false, () -> {
                    browser.library.clearHistory();
                    browser.forgetClosed();
                    browser.favicons.clear();
                    browser.runtime.getStorageController().clearData(StorageController.ClearFlags.ALL);
                    after.run();
                })
                .show();
    }
}
