package io.github.zinosaure.portolan;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.database.Cursor;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.provider.DocumentsContract;
import android.provider.OpenableColumns;
import android.text.format.Formatter;
import android.util.Log;
import android.widget.Toast;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.security.SecureRandom;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Files going between this phone and a server, or from the web to this phone, one at a time and piece by piece. A lost network
 * only delays them; if Android stops the app, what was left has to be done again.
 */
public final class PhoneTransfers extends Service {
    private static final String TAG = "PortolanTransfers", CHANNEL = "exchanges", CANCEL = "cancel";
    private static final int ONGOING = 2, PIECE = 4 << 20;
    private static final long PATIENCE = 10 * 60_000;

    private final ExecutorService queue = Executors.newSingleThreadExecutor();
    private final Handler ui = new Handler(Looper.getMainLooper());
    private NotificationManager notifications;
    private int waiting, sequence;
    private long shown;
    private volatile boolean cancelled; // the one under way

    private static volatile String current = ""; // the exchange under way
    /** From the web: with its cookies, so never written down. */
    private static final Map<String, Web.Order> orders = new ConcurrentHashMap<>();

    static void download(Context context, List<RemoteFile> files) {
        PhoneFolder to = PhoneFolder.last(context);

        for (RemoteFile file : files) {
            try {
                begin(context, Exchanges.add(context, Exchanges.DOWN, file.name(), file.size(), to.label(context), file.keep().put("to", to.tree())), null);
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        }
    }

    /** From the web, without any server. */
    static void save(Context context, Web.Order order) {
        PhoneFolder to = PhoneFolder.last(context);
        String id = Exchanges.add(context, Exchanges.WEB, order.name().isEmpty() ? Web.name(null, order.url()) : order.name(), 0, to.label(context), null);
        orders.put(id, order);
        begin(context, id, null);
    }

    static void upload(Context context, List<Uri> uris, Server.Folder to) {
        for (Uri uri : uris) {
            Intent intent = new Intent().putExtra("server", to.server()).putExtra("root", to.root()).putExtra("dir", to.dir());
            // The right to read a shared file ends with the screen that received it, unless passed on.
            intent.setClipData(ClipData.newRawUri("", uri));
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            begin(context, Exchanges.add(context, Exchanges.UP, context.getString(R.string.a_file), 0, to.label(context), null), intent);
        }
    }

    private static void begin(Context context, String id, Intent more) {
        context.startForegroundService((more == null ? new Intent() : more).setClass(context, PhoneTransfers.class).putExtra("exchange", id));
    }

    static boolean canRetry(JSONObject one) {
        return one.has("again") || orders.containsKey(one.optString("id"));
    }

    /** In the folder of now: the one of before may be why it failed. */
    static void retry(Context context, String id) {
        PhoneFolder to = PhoneFolder.last(context);
        Exchanges.change(context, id, one -> {
            one.put("state", "queued").put("received", 0).put("where", to.label(context));
            one.remove("error");

            if (one.has("again")) {
                one.getJSONObject("again").put("to", to.tree());
            }
        });
        begin(context, id, null);
    }

    /** Stops it, or takes it off the queue. */
    static void cancel(Context context, String id) {
        if (id.equals(current)) {
            context.startForegroundService(cancel(context));
        } else {
            Exchanges.remove(context, id);
            orders.remove(id);
        }
    }

    /** To start, to have the one under way stop. */
    private static Intent cancel(Context context) {
        return new Intent(context, PhoneTransfers.class).setAction(CANCEL);
    }

    @Override
    public void onCreate() {
        super.onCreate();
        notifications = getSystemService(NotificationManager.class);
        DownloadWatcher.createProgress(this, CHANNEL, R.string.channel_transfers);
        notifications.deleteNotificationChannel("transfers"); // was among the silent ones, that some phones hide
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        startForeground(ONGOING, notification("", 0, 0), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);

        if (CANCEL.equals(intent.getAction())) {
            cancelled = true;

            if (waiting == 0) {
                stopSelf();
            }

            return START_NOT_STICKY;
        }
        waiting++;
        queue.execute(() -> {
            run(intent.getStringExtra("exchange"), intent);
            ui.post(() -> {
                if (--waiting == 0) {
                    stopSelf();
                }
            });
        });

        return START_NOT_STICKY;
    }

    private void run(String id, Intent intent) {
        JSONObject one = Exchanges.get(this, id);

        if (one == null) { // taken off the queue
            return;
        }
        cancelled = false;
        current = id;
        Exchanges.change(this, id, begun -> begun.put("state", "running"));
        String way = one.optString("way"), failure = null, name = one.optString("name");
        boolean lost = false;

        try {
            Uri file = null;

            if (way.equals(Exchanges.UP)) {
                name = upload(intent.getClipData().getItemAt(0).getUri(), new Server.Folder(intent.getStringExtra("server"), intent.getStringExtra("root"), intent.getStringExtra("dir")));
            } else if (way.equals(Exchanges.WEB)) {
                file = save(orders.get(id), PhoneFolder.last(this));
            } else {
                file = download(RemoteFile.kept(one.getJSONObject("again")), new PhoneFolder(one.getJSONObject("again").optString("to")));
            }
            String said = name, uri = file == null ? "" : file.toString();
            Exchanges.change(this, id, done -> done.put("state", "done").put("name", way.equals(Exchanges.UP) ? said : done.optString("name")).put("uri", uri)
                    .put("type", RemoteFile.type(done.optString("name"))).put("received", Math.max(done.optLong("size"), done.optLong("received"))));
            orders.remove(id);
        } catch (IOException | RuntimeException | JSONException e) { // the apps that share files throw what they like
            Log.w(TAG, "transfer failed", e);
            lost = e instanceof PhoneFolder.Lost;
            failure = e instanceof Server.Refusal ? e.getMessage()
                    : e instanceof Web.Refusal refusal ? getString(R.string.site_refuses_file, refusal.status)
                    : lost ? getString(R.string.folder_lost) : getString(R.string.connection_lost);
        }
        current = "";

        if (cancelled && failure != null) { // the person knows
            Exchanges.remove(this, id);
            orders.remove(id);

            return;
        }
        String detail = failure;
        String title = getString(failure != null ? R.string.transfer_failed : way.equals(Exchanges.UP) ? R.string.sent_to_pc : R.string.saved);

        if (lost) {
            PhoneFolder.keep(this, null);
        }

        if (failure != null) {
            Exchanges.change(this, id, failed -> failed.put("state", "failed").put("error", detail));
        }
        JSONObject now = Exchanges.get(this, id);
        String text = now == null ? name : now.optString("name");
        ui.post(() -> {
            if (notifications.areNotificationsEnabled()) {
                notifications.notify(TAG, sequence++, notification(title, detail == null ? text : text + ": " + detail));
            } else {
                Toast.makeText(this, title + "\n" + text, Toast.LENGTH_LONG).show();
            }
        });
    }

    private interface Attempt<T> {
        T run() throws IOException;
    }

    /** Waits out a network that comes and goes, but not an answer that says no. */
    private <T> T patiently(Attempt<T> attempt) throws IOException {
        long until = System.currentTimeMillis() + PATIENCE, pause = 1000;

        while (true) {
            try {
                return attempt.run();
            } catch (Server.Refusal e) {
                throw e;
            } catch (IOException e) {
                boolean no = e instanceof Web.Refusal refusal && refusal.status < 500 && refusal.status != 429;

                if (no || cancelled || System.currentTimeMillis() > until) {
                    throw e;
                }

                try {
                    Thread.sleep(pause);
                } catch (InterruptedException stopped) {
                    throw e;
                }
                pause = Math.min(2 * pause, 30_000);
            }
        }
    }

    private Uri download(RemoteFile file, PhoneFolder to) throws IOException {
        return to.write(this, file.name(), file.type(), opened -> {
            try (OutputStream out = new FileOutputStream(opened.getFileDescriptor())) {
                copy(file, out);
            }
        });
    }

    private void stopIfAsked() throws IOException {
        if (cancelled) {
            throw new IOException("cancelled");
        }
    }

    /** A file as it is, or a video put together here first. */
    private Uri save(Web.Order order, PhoneFolder to) throws IOException {
        if (order == null) {
            throw new IOException("the app was closed meanwhile");
        }
        Web web = new Web(order.url(), order.headers(), order.route());

        if (!order.stream() && !order.sound()) {
            return keep(order, web, to);
        }
        String name = order.name().isEmpty() ? "video" + (order.sound() ? ".m4a" : ".mp4") : order.name();
        File folder = new File(getCacheDir(), "made"), made = new File(folder, "video");
        folder.mkdirs();
        name(name);
        Exchanges.change(this, current, one -> one.put("percent", true));

        try {
            VideoMaker.make(this, web, order, made, percent -> progress(name, percent, 100), () -> cancelled);

            return to.write(this, name, order.sound() ? "audio/mp4" : "video/mp4", file -> {
                try (InputStream in = new FileInputStream(made); OutputStream out = new FileOutputStream(file.getFileDescriptor())) {
                    in.transferTo(out);
                }
            });
        } finally {
            long size = made.length();
            Exchanges.change(this, current, one -> {
                one.remove("percent");
                one.put("size", size);
            });
            made.delete();
        }
    }

    /** It goes on where it stopped, when the site knows how to. */
    private Uri keep(Web.Order order, Web web, PhoneFolder to) throws IOException {
        HttpURLConnection first = patiently(() -> web.open(order.url(), 0, 0));
        String name = order.name().isEmpty() ? Web.name(first.getHeaderField("Content-Disposition"), first.getURL().toString()) : order.name();
        String type = first.getContentType() == null ? "application/octet-stream" : first.getContentType().split(";")[0], mark = mark(first);
        long size = Math.max(0, first.getContentLengthLong());
        name(name);
        progress(name, 0, size);

        return to.write(this, name, type, file -> {
            try (FileOutputStream out = new FileOutputStream(file.getFileDescriptor())) {
                HttpURLConnection connection = first;
                long until = System.currentTimeMillis() + PATIENCE;

                while (true) {
                    try (InputStream in = connection.getInputStream()) {
                        byte[] buffer = new byte[1 << 16];

                        for (int n; (n = in.read(buffer)) > 0; ) {
                            out.write(buffer, 0, n);
                            until = System.currentTimeMillis() + PATIENCE;
                            progress(name, out.getChannel().position(), size);
                            stopIfAsked();
                        }

                        if (size == 0 || out.getChannel().position() == size) {
                            return;
                        }
                    } catch (IOException e) {
                        Log.i(TAG, name + ": " + e);
                    }
                    stopIfAsked();

                    if (System.currentTimeMillis() > until) {
                        throw new IOException("given up");
                    }
                    long at = out.getChannel().position();
                    connection = patiently(() -> web.open(order.url(), at, 0));
                    boolean same = connection.getResponseCode() == HttpURLConnection.HTTP_PARTIAL && Objects.equals(mark, mark(connection));

                    if (!same) { // all of it again, or another file
                        out.getChannel().truncate(0);

                        if (connection.getResponseCode() == HttpURLConnection.HTTP_PARTIAL) {
                            connection = patiently(() -> web.open(order.url(), 0, 0));
                        }
                    }
                }
            }
        });
    }

    /** What changes when the file does. */
    private static String mark(HttpURLConnection connection) {
        return connection.getHeaderField("ETag") != null ? connection.getHeaderField("ETag") : connection.getHeaderField("Last-Modified");
    }

    /** What it is called, once that is known. */
    private void name(String name) {
        Exchanges.change(this, current, one -> one.put("name", name));
    }

    private void copy(RemoteFile file, OutputStream out) throws IOException {
        Server server = Server.of(this, file.server());
        String version = "";

        for (long at = 0, size = 1; at < size; ) {
            JSONObject request = put(put(file.json(), "offset", at), "version", version);
            Server.Piece piece = patiently(() -> server.readNow("read", request));
            size = piece.about().optLong("size");
            version = piece.about().optString("version");
            out.write(piece.bytes());
            at += piece.bytes().length;

            if (piece.bytes().length == 0 && at < size) {
                throw new IOException("nothing more to read");
            }
            progress(file.name(), at, size);
            stopIfAsked();
        }
    }

    private String upload(Uri uri, Server.Folder to) throws IOException {
        Server server = Server.of(this, to.server());
        String name = "file";
        long size = -1, modified = 0;

        try (Cursor row = getContentResolver().query(uri, null, null, null, null)) {
            if (row != null && row.moveToFirst()) {
                int column = row.getColumnIndex(OpenableColumns.DISPLAY_NAME);

                if (column >= 0 && !row.isNull(column)) {
                    name = row.getString(column);
                }
                column = row.getColumnIndex(OpenableColumns.SIZE);

                if (column >= 0 && !row.isNull(column)) {
                    size = row.getLong(column);
                }
                column = row.getColumnIndex(DocumentsContract.Document.COLUMN_LAST_MODIFIED);

                if (column >= 0 && !row.isNull(column)) {
                    modified = row.getLong(column);
                }
            }
        }
        // What the other app declares may be missing or wrong.
        try (android.content.res.AssetFileDescriptor opened = getContentResolver().openAssetFileDescriptor(uri, "r")) {
            if (opened != null && opened.getLength() >= 0) {
                size = opened.getLength();
            }
        } catch (FileNotFoundException e) {
            throw new IOException(e);
        }

        if (size < 0) {
            size = count(uri);
        }

        byte[] random = new byte[6];
        new SecureRandom().nextBytes(random);
        StringBuilder id = new StringBuilder();

        for (byte b : random) {
            id.append(String.format("%02x", b));
        }
        JSONObject request = to.json();
        put(put(put(put(request, "name", name), "upload", id.toString()), "size", size), "modified", modified);

        name(name);
        long at = 0;
        InputStream in = getContentResolver().openInputStream(uri);

        try {
            while (true) {
                byte[] piece = in.readNBytes((int) Math.min(PIECE, size - at));

                if (at + piece.length < size && piece.length < PIECE) {
                    throw new IOException("the file is shorter than announced");
                }
                put(request, "offset", at);
                JSONObject answer = patiently(() -> server.writeNow(request, piece));

                if (!answer.optString("name").isEmpty()) {
                    return answer.optString("name");
                }
                long received = answer.optLong("received");

                if (received != at + piece.length) { // the server is elsewhere: start again from there
                    in.close();
                    in = getContentResolver().openInputStream(uri);
                    in.skipNBytes(received);
                }
                at = received;
                progress(name, at, size);
                stopIfAsked();
            }
        } finally {
            in.close();
        }
    }

    private long count(Uri uri) throws IOException {
        try (InputStream in = getContentResolver().openInputStream(uri)) {
            return in.transferTo(OutputStream.nullOutputStream());
        }
    }

    private static JSONObject put(JSONObject json, String name, Object value) {
        try {
            return json.put(name, value);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void progress(String name, long at, long size) {
        Exchanges.progress(current, at, size);
        long now = System.currentTimeMillis();

        if (now - shown < 700) {
            return; // Android drops faster updates
        }
        shown = now;
        notifications.notify(ONGOING, notification(name, at, size));
    }

    private Notification notification(String name, long at, long size) {
        String done = size == 0 ? "" : getString(R.string.percent, 100 * at / size)
                + (size == 100 ? "" : ", " + getString(R.string.progress, Formatter.formatShortFileSize(this, at), Formatter.formatShortFileSize(this, size)));

        return DownloadWatcher.ongoing(this, CHANNEL, at, size).setContentTitle(name.isEmpty() ? getString(R.string.transferring) : name)
                .setContentText(done).setContentIntent(files())
                .addAction(new Notification.Action.Builder(Icon.createWithResource(this, R.drawable.close), getString(R.string.cancel), PendingIntent.getForegroundService(this, 3,
                        cancel(this), PendingIntent.FLAG_IMMUTABLE)).build()).build();
    }

    private PendingIntent files() {
        return PendingIntent.getActivity(this, 1, new Intent(this, DownloadsActivity.class), PendingIntent.FLAG_IMMUTABLE);
    }

    private Notification notification(String title, String text) {
        return builder().setContentTitle(title).setContentText(text).setAutoCancel(true).build();
    }

    private Notification.Builder builder() {
        return new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.download).setContentIntent(files());
    }

    @Override
    public void onTimeout(int id, int type) {
        stopSelf();
    }

    @Override
    public void onDestroy() {
        queue.shutdownNow();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
