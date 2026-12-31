package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageInstaller;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.text.format.Formatter;
import android.util.Log;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.DigestInputStream;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;

/**
 * Finds and installs a newer version of this app: the one published on GitHub, or that of a server which is being developed, and which tells
 * its checksum encrypted. In both cases Android checks that the same key signed it.
 */
public final class Updater extends BroadcastReceiver {
    private static final String TAG = "PortolanUpdater";

    private static Update known;

    /** From this server, or from this address when it is null. */
    record Update(int code, String name, String sha256, Server server, String address) {
        String url() {
            return server != null ? server.route() + "/app/" + sha256 : address;
        }
    }

    /** What a server says of its app, or null when it says nothing, as all do but those in development, or when it is not newer than this one. */
    static Update offered(JSONObject news, Server server) {
        JSONObject latest = news.optJSONObject("update");

        return latest != null && latest.optInt("code") > BuildConfig.VERSION_CODE
                ? new Update(latest.optInt("code"), latest.optString("name"), latest.optString("sha256"), server, "") : null;
    }

    /** The same with what GitHub says of the last release. */
    static Update published(JSONObject release) throws JSONException {
        String name = release.getString("tag_name").replaceFirst("^v", "");
        String[] numbers = name.split("-")[0].split("\\.");
        int code = 0;

        for (int i = 0; i < 3; i++) { // as in build.gradle
            code = code * 100 + Integer.parseInt(numbers[i]);
        }
        JSONArray files = release.getJSONArray("assets");

        for (int i = 0; i < files.length() && code > BuildConfig.VERSION_CODE; i++) {
            JSONObject file = files.getJSONObject(i);

            if (file.getString("name").endsWith(".apk") && file.optString("digest").startsWith("sha256:")) {
                return new Update(code, name, file.getString("digest").substring(7), null, file.getString("browser_download_url"));
            }
        }

        return null;
    }

    /** The newest one that was heard of, for the screens to show. Null when this version is the latest. UI thread only, as all that follows. */
    static Update known() {
        return known;
    }

    static void learn(Update found) {
        if (found != null && (known == null || found.code() > known.code())) {
            known = found;
        }
    }

    /** When the app is opened, GitHub is asked once a day at most. The rest of the day, what it said is enough. */
    static void daily(Context context, Runnable learnt) {
        SharedPreferences saved = context.getSharedPreferences("updates", Context.MODE_PRIVATE);
        long now = System.currentTimeMillis();

        if (Math.abs(now - saved.getLong("asked", 0)) < 24 * 3_600_000) {
            try {
                learn(published(new JSONObject(saved.getString("said", "{}"))));
            } catch (JSONException | RuntimeException e) {
                Log.i(TAG, "nothing known: " + e.getMessage());
            }
            learnt.run();

            return;
        }
        askGitHub(context, found -> learnt.run(), learnt);
    }

    private static void askGitHub(Context context, Consumer<Update> done, Runnable failed) {
        SharedPreferences saved = context.getSharedPreferences("updates", Context.MODE_PRIVATE);
        saved.edit().putLong("asked", System.currentTimeMillis()).apply();
        Handler ui = new Handler(Looper.getMainLooper());
        new Thread(() -> {
            try {
                String said = read(BuildConfig.RELEASES);
                Update found = published(new JSONObject(said));
                saved.edit().putString("said", said).apply();
                ui.post(() -> {
                    learn(found);
                    done.accept(found);
                });
            } catch (IOException | JSONException | RuntimeException e) { // nothing published, or not as expected
                Log.w(TAG, "nothing learnt", e);
                ui.post(failed);
            }
        }).start();
    }

    /** Asks now: GitHub, and the servers, since one that is being developed offers its own app. Null when this version is the latest. */
    static void look(Context context, Consumer<Update> done, Consumer<String> failed) {
        List<Server> servers = Server.all(context);
        boolean[] silent = {false};
        int[] left = {servers.size() + 1};
        Runnable answered = () -> {
            if (--left[0] > 0) {
                return;
            }

            if (known == null && silent[0]) {
                failed.accept(context.getString(R.string.not_checked));
            } else {
                done.accept(known);
            }
        };
        askGitHub(context, found -> answered.run(), () -> {
            silent[0] = true;
            answered.run();
        });

        for (Server server : servers) {
            server.<JSONObject>call("home", new JSONObject(), news -> {
                learn(offered(news, server));
                answered.run();
            }, error -> answered.run());
        }
    }

    private static String read(String address) throws IOException {
        HttpURLConnection connection = (HttpURLConnection) new URL(address).openConnection();
        connection.setConnectTimeout(10_000);
        connection.setReadTimeout(10_000);
        connection.setRequestProperty("User-Agent", "Portolan"); // Android's own names the phone

        try (InputStream in = connection.getInputStream()) {
            return new String(in.readNBytes(1 << 20), StandardCharsets.UTF_8);
        } finally {
            connection.disconnect();
        }
    }

    static void offer(Activity activity, Update found) {
        Sheet.confirm(activity, activity.getString(R.string.update_found, found.name()), activity.getString(R.string.update_how), R.string.install, () -> install(activity, found));
    }

    /** Needs Android's permission first: opens the page that gives it. Then a panel tells how far the download is. */
    static void install(Activity activity, Update update) {
        if (!activity.getPackageManager().canRequestPackageInstalls()) {
            Toast.makeText(activity, R.string.allow_installs, Toast.LENGTH_LONG).show();
            activity.startActivity(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + activity.getPackageName())));

            return;
        }
        Context context = activity.getApplicationContext();
        Handler ui = new Handler(Looper.getMainLooper());
        String url = update.url();
        AtomicBoolean cancelled = new AtomicBoolean();
        ProgressBar bar = DownloadsActivity.bar(activity);
        TextView far = Ui.text(activity, "", 14, R.attr.look_muted, 500);
        Sheet panel = new Sheet(activity).head(R.drawable.download, activity.getString(R.string.update_name, update.name()), activity.getString(R.string.updating))
                .add(bar, 4).add(far, 6).whenCancelled(() -> cancelled.set(true));
        panel.buttons(R.string.cancel, () -> cancelled.set(true), 0).show();
        bar.setIndeterminate(true); // until the server answers
        long began = SystemClock.elapsedRealtime();
        Progress progress = (received, whole) -> ui.post(() -> {
            bar.setIndeterminate(whole <= 0 || received == whole);
            bar.setProgress((int) (1000 * received / Math.max(1, whole)));
            String amount = Formatter.formatShortFileSize(context, received);
            long speed = 1000 * received / Math.max(1, SystemClock.elapsedRealtime() - began);
            far.setText(received == whole ? context.getString(R.string.update_ready) : whole <= 0 ? amount
                    : context.getString(R.string.percent, 100 * received / whole) + " · "
                    + context.getString(R.string.progress, amount, Formatter.formatShortFileSize(context, whole)) + DownloadsActivity.left(context, whole - received, speed));
        });
        answered = () -> {
            if (!activity.isDestroyed()) {
                panel.dismiss();
            }
        };
        new Thread(() -> {
            PackageInstaller installer = context.getPackageManager().getPackageInstaller();
            int id = -1;

            try {
                id = installer.createSession(new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL));

                try (PackageInstaller.Session session = installer.openSession(id)) {
                    copy(url, update.sha256(), session, progress, cancelled);
                    // Mutable: the installer adds its answer to it.
                    session.commit(PendingIntent.getBroadcast(context, id, new Intent(context, Updater.class),
                            PendingIntent.FLAG_UPDATE_CURRENT | (android.os.Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0))
                            .getIntentSender());
                }
            } catch (IOException | NoSuchAlgorithmException | SecurityException e) {
                Log.w(TAG, "not installed", e);

                if (id >= 0) {
                    installer.abandonSession(id);
                }

                if (!cancelled.get()) {
                    ui.post(() -> {
                        answer();
                        Toast.makeText(context, R.string.not_updated, Toast.LENGTH_LONG).show();
                    });
                }
            }
        }).start();
    }

    private interface Progress {
        /** Whole is 0 when nothing tells. */
        void at(long received, long whole);
    }

    private static Runnable answered = () -> { }; // closes the panel, once Android asks its own question

    private static void answer() {
        answered.run();
        answered = () -> { };
    }

    private static void copy(String url, String expected, PackageInstaller.Session session, Progress progress, AtomicBoolean cancelled)
            throws IOException, NoSuchAlgorithmException {
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        HttpURLConnection connection = (HttpURLConnection) new URL(url).openConnection();
        connection.setConnectTimeout(10_000);
        connection.setReadTimeout(30_000);
        connection.setRequestProperty("User-Agent", "Portolan");
        connection.setRequestProperty("Accept-Encoding", "identity"); // compressed on the way, its size would not be known

        try (InputStream in = new DigestInputStream(connection.getInputStream(), digest);
             OutputStream out = session.openWrite("app", 0, -1)) {
            byte[] buffer = new byte[65536];
            long whole = Math.max(0, connection.getContentLengthLong()), received = 0, told = 0;

            for (int n; (n = in.read(buffer)) > 0; ) {
                out.write(buffer, 0, n);
                received += n;

                if (cancelled.get()) {
                    throw new IOException("cancelled");
                }

                if (SystemClock.elapsedRealtime() - told > 200 || received == whole) {
                    told = SystemClock.elapsedRealtime();
                    progress.at(received, whole);
                }
            }
            session.fsync(out);
        } finally {
            connection.disconnect();
        }
        StringBuilder found = new StringBuilder();

        for (byte b : digest.digest()) {
            found.append(String.format("%02x", b));
        }

        if (!found.toString().equals(expected)) {
            throw new IOException("wrong checksum");
        }

        if (cancelled.get()) {
            throw new IOException("cancelled");
        }
    }

    @Override
    public void onReceive(Context context, Intent answer) {
        answer();
        int status = answer.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);

        if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent confirm = answer.getParcelableExtra(Intent.EXTRA_INTENT);
            context.startActivity(confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } else if (status != PackageInstaller.STATUS_SUCCESS) {
            Log.w(TAG, answer.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) + "");
            Toast.makeText(context, R.string.not_updated, Toast.LENGTH_LONG).show();
        }
    }
}
