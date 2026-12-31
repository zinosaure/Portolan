package io.github.zinosaure.portolan;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;
import android.util.AtomicFile;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.mozilla.geckoview.GeckoRuntime;
import org.mozilla.geckoview.GeckoSession;
import org.mozilla.geckoview.WebResponse;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** The engine and the tabs. They belong to the process and outlive the screen. UI thread only. */
final class Browser {
    static final String HOME = "https://duckduckgo.com/";
    private static final String TAG = "PortolanBrowser";
    private static Browser instance;

    /** The main screen, while there is one. */
    interface Ui {
        MainActivity activity();

        void show(Tab tab);

        void changed(Tab tab);

        void download(WebResponse response);

        void contextMenu(Tab tab, GeckoSession.ContentDelegate.ContextElement element);

        void openElsewhere(Tab tab, String uri);

        void fullScreen(boolean full);

        void showPanel(GeckoSession session);

        /** The way out is closed, for this reason: another one has to be chosen. */
        void askExit(String problem);

        /** One of the buttons beside a video was touched. */
        void watch(Tab tab, JSONObject said);
    }

    final Context context;
    final GeckoRuntime runtime;
    final Bridge bridge = new Bridge();
    final Library library;
    final Favicons favicons;
    final AdBlocker adBlocker;
    final News news;
    final Exits exits;
    private static final int MOST_CLOSED = 20;
    private final List<Tab> tabs = new ArrayList<>(), closed = new ArrayList<>();
    private final ExecutorService background = Executors.newSingleThreadExecutor();
    private final AtomicFile file;
    private Tab current;
    private Ui ui;

    static Browser get(Context context) {
        if (instance == null) {
            instance = new Browser(context.getApplicationContext());
        }

        return instance;
    }

    private Browser(Context context) {
        this.context = context;
        runtime = GeckoRuntime.create(context);
        library = new Library(context);
        favicons = new Favicons(context, runtime);
        file = new AtomicFile(new File(context.getFilesDir(), "tabs.json"));
        bridge.install(this, runtime);
        Zoom.apply(context, runtime);
        adBlocker = new AdBlocker(context, this, runtime);
        news = new News(this);
        exits = new Exits(this);
        restore();
        inBackground(() -> Uploads.clear(context));
    }

    void inBackground(Runnable work) {
        background.execute(work);
    }

    Ui ui() {
        return ui;
    }

    void attach(Ui screen) {
        ui = screen;

        if (current == null) {
            open(HOME, false);
        } else {
            select(current);
        }
    }

    void detach(Ui screen) {
        if (ui == screen) {
            ui = null;
        }
    }

    /** There is a way out, perhaps not the same: what was loaded by the other one is loaded again. */
    void moved(boolean again) {
        if (again) {
            tabs.forEach(Tab::sleep);
        }

        if (current != null && ui != null) {
            select(current);
        }
    }

    List<Tab> tabs() {
        return Collections.unmodifiableList(tabs);
    }

    /** The latest first, as long as the app runs. Private ones are not kept. */
    List<Tab> closed() {
        return Collections.unmodifiableList(closed);
    }

    void reopen(Tab tab) {
        closed.remove(tab);

        try {
            Tab again = Tab.restore(this, tab.save());
            select(add(again));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    void closeAll(boolean secret) {
        for (Tab tab : new ArrayList<>(tabs)) {
            if (tab.secret == secret && tab != current) {
                close(tab);
            }
        }

        if (current.secret == secret) {
            close(current);
        }
    }

    void forgetClosed() {
        closed.clear();
    }

    Tab current() {
        return current;
    }

    Tab find(GeckoSession session) {
        for (Tab tab : tabs) {
            if (tab.session == session) {
                return tab;
            }
        }

        return null;
    }

    void open(String url, boolean secret) {
        Tab tab = add(new Tab(this, secret, false));
        tab.url = url;
        select(tab);
    }

    /** A session for Gecko to open and load itself, shown once it has. */
    GeckoSession openForGecko(boolean secret) {
        Tab tab = add(new Tab(this, secret, true));
        new Handler(Looper.getMainLooper()).post(() -> {
            if (tabs.contains(tab)) {
                select(tab);
            }
        });

        return tab.session;
    }

    private Tab add(Tab tab) {
        tabs.add(current == null ? tabs.size() : tabs.indexOf(current) + 1, tab);
        adBlocker.attach(tab);
        bridge.attach(tab);

        return tab;
    }

    void select(Tab tab) {
        if (current != null && current != tab) {
            current.session.setActive(false);
            runtime.getWebExtensionController().setTabActive(current.session, false);
        }
        current = tab;
        tab.wake();

        if (ui != null) {
            ui.show(tab);
        }
        runtime.getWebExtensionController().setTabActive(tab.session, true);
    }

    /** The next tab for 1, the one before for -1, and round again. False when there is no other. */
    boolean step(int by) {
        if (tabs.size() < 2) {
            return false;
        }
        select(tabs.get(Math.floorMod(tabs.indexOf(current) + by, tabs.size())));

        return true;
    }

    void close(Tab tab) {
        int at = tabs.indexOf(tab);

        if (at < 0) {
            return;
        }
        tabs.remove(tab);

        if (!tab.secret && tab.url.startsWith("http")) {
            closed.add(0, tab);

            if (closed.size() > MOST_CLOSED) {
                closed.remove(MOST_CLOSED);
            }
        }

        for (Tab other : tabs) {
            if (other.opener == tab) {
                other.opener = null;
            }
        }

        if (current == tab) {
            current = null;

            if (tab.opener != null) {
                select(tab.opener);
            } else if (!tabs.isEmpty()) {
                select(tabs.get(Math.max(0, at - 1))); // where a new tab was opened from
            } else {
                open(HOME, false);
            }
        } else if (ui != null) {
            ui.changed(current);
        }
        tab.silent();
        tab.session.close();
    }

    void changed(Tab tab) {
        if (ui != null && tab == current) {
            ui.changed(tab);
        }
    }

    /** Private tabs are never written. */
    void save() {
        try {
            JSONArray saved = new JSONArray();
            int selected = 0;

            for (Tab tab : tabs) {
                if (tab.secret) {
                    continue;
                }

                if (tab == current) {
                    selected = saved.length();
                }
                saved.put(tab.save());
            }
            byte[] data = new JSONObject().put("tabs", saved).put("selected", selected).toString()
                    .getBytes(StandardCharsets.UTF_8);
            inBackground(() -> {
                FileOutputStream out = null;

                try {
                    out = file.startWrite();
                    out.write(data);
                    file.finishWrite(out);
                } catch (IOException e) {
                    file.failWrite(out);
                    Log.w(TAG, "tabs not saved", e);
                }
            });
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void restore() {
        try {
            JSONObject saved = new JSONObject(new String(file.readFully(), StandardCharsets.UTF_8));
            JSONArray all = saved.getJSONArray("tabs");

            for (int i = 0; i < all.length(); i++) {
                Tab tab = Tab.restore(this, all.getJSONObject(i));
                tabs.add(tab);
                adBlocker.attach(tab);
                bridge.attach(tab);

                if (i == saved.optInt("selected")) {
                    current = tab;
                }
            }
        } catch (FileNotFoundException e) {
            // first start
        } catch (IOException | JSONException e) {
            Log.w(TAG, "tabs not restored", e);
        }
    }
}
