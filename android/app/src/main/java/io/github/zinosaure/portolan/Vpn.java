package io.github.zinosaure.portolan;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;

import com.wireguard.android.backend.Backend;
import com.wireguard.android.backend.GoBackend;
import com.wireguard.android.backend.Tunnel;
import com.wireguard.config.Config;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.StringReader;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;

/**
 * The way home: the WireGuard profile that a server gives its phones. It carries this app only, never the others, and lasts as long
 * as the app does. Android wants to be asked first: see BaseActivity.startVpn. UI thread only.
 */
final class Vpn implements Tunnel {
    private static final String TAG = "PortolanVpn";
    private static final int TRIES = 3;
    private static volatile Vpn instance;

    /** What changes without having been asked for here. */
    interface Watcher {
        void vpnStarted();

        /** By another VPN, or in the settings of Android. */
        void vpnLost();

        void networkChanged();
    }

    private final Context context;
    private final ExecutorService background = Executors.newSingleThreadExecutor();
    private final Handler ui = new Handler(Looper.getMainLooper());
    private Backend backend; // on the background thread
    private Watcher watcher;
    private String owner = ""; // the server whose profile is in use
    private volatile boolean wanted;
    private volatile State state = State.DOWN;

    static Vpn get(Context context) {
        if (instance == null) {
            instance = new Vpn(context.getApplicationContext());
        }

        return instance;
    }

    private Vpn(Context context) {
        this.context = context;
        context.getSystemService(ConnectivityManager.class).registerDefaultNetworkCallback(new ConnectivityManager.NetworkCallback() {
            @Override
            public void onAvailable(Network network) {
                Server.forgetRoutes();

                if (watcher != null) {
                    watcher.networkChanged();
                }
            }
        }, ui);
    }

    void watch(Watcher watcher) {
        this.watcher = watcher;
    }

    /** Whether this server gave a profile. */
    static boolean known(Server server) {
        return !server.kept("vpn").isEmpty();
    }

    boolean up() {
        return state == State.UP;
    }

    /** The same, from any thread. */
    static boolean running() {
        Vpn one = instance;

        return one != null && one.up();
    }

    /** Answers once the server was reached through it. */
    void start(Server server, Runnable done, Consumer<String> failed) {
        if (up() && owner.equals(server.id)) {
            done.run();

            return;
        }
        String profile = server.kept("vpn").replaceFirst("(?m)^\\[Interface]\\s*$", "[Interface]\nIncludedApplications = " + BuildConfig.APPLICATION_ID);
        owner = server.id;
        background.execute(() -> {
            try {
                Config config = Config.parse(new BufferedReader(new StringReader(profile)));

                if (backend == null) {
                    backend = new GoBackend(context);
                }
                down(); // that of another server
                wanted = true;
                backend.setState(this, State.UP, config);
                ui.post(() -> check(server, TRIES, done, failed));
            } catch (Exception e) { // the library declares nothing narrower
                Log.w(TAG, "not started", e);
                ui.post(() -> stop(() -> failed.accept(context.getString(R.string.vpn_failed))));
            }
        });
    }

    /** WireGuard says nothing when nobody answers at the other end. Only the server can tell. */
    private void check(Server server, int tries, Runnable done, Consumer<String> failed) {
        Server.forgetRoutes();
        server.<JSONObject>call("home", new JSONObject(), news -> {
            if (!up()) {
                failed.accept(context.getString(R.string.vpn_failed));

                return;
            }

            if (watcher != null) {
                watcher.vpnStarted();
            }
            done.run();
        }, error -> {
            if (tries > 1 && up()) {
                ui.postDelayed(() -> check(server, tries - 1, done, failed), 1000);
            } else {
                stop(() -> failed.accept(context.getString(R.string.vpn_silent)));
            }
        });
    }

    void stop(Runnable done) {
        background.execute(() -> {
            try {
                down();
            } catch (Exception e) {
                Log.w(TAG, "not stopped", e);
            }
            ui.post(done);
        });
    }

    private void down() throws Exception {
        wanted = false;

        if (state != State.DOWN) {
            backend.setState(this, State.DOWN, null);
        }
    }

    @Override
    public String getName() {
        return "portolan";
    }

    @Override
    public void onStateChange(State latest) {
        state = latest;
        Log.i(TAG, "VPN " + latest);

        if (latest == State.DOWN && wanted) {
            wanted = false;
            ui.post(() -> {
                if (watcher != null) {
                    watcher.vpnLost();
                }
            });
        }
    }
}
