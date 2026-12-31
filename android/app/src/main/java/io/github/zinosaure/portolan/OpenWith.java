package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.net.Uri;
import android.util.Log;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import androidx.core.content.FileProvider;

import org.json.JSONException;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;
import java.util.function.IntConsumer;

/** Hands files to another application, through a copy in the cache. */
final class OpenWith {
    private static final String TAG = "PortolanOpenWith";

    static void open(Activity activity, Server server, RemoteFile file) {
        fetch(activity, server, List.of(file), uris -> start(activity, new Intent(Intent.ACTION_VIEW).setDataAndType(uris.get(0), file.type())));
    }

    static void share(Activity activity, Server server, List<RemoteFile> files) {
        fetch(activity, server, files, uris -> {
            String type = files.stream().map(RemoteFile::type).distinct().count() == 1 ? files.get(0).type() : "*/*";
            Intent intent = uris.size() == 1 ? new Intent(Intent.ACTION_SEND).putExtra(Intent.EXTRA_STREAM, uris.get(0))
                    : new Intent(Intent.ACTION_SEND_MULTIPLE).putParcelableArrayListExtra(Intent.EXTRA_STREAM, uris);
            ClipData named = ClipData.newRawUri("", uris.get(0)); // Android gives the right to read what is in there

            for (Uri uri : uris.subList(1, uris.size())) {
                named.addItem(new ClipData.Item(uri));
            }
            intent.setType(type).setClipData(named);
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            start(activity, Intent.createChooser(intent, null));
        });
    }

    private static void start(Activity activity, Intent intent) {
        try {
            activity.startActivity(intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
        } catch (ActivityNotFoundException e) {
            Toast.makeText(activity, R.string.no_app, Toast.LENGTH_LONG).show();
        }
    }

    private static void fetch(Activity activity, Server server, List<RemoteFile> files, Consumer<ArrayList<Uri>> ready) {
        AtomicBoolean cancelled = new AtomicBoolean();
        TextView percent = Ui.text(activity, "0 %", 14, R.attr.look_muted, 500);
        ProgressBar bar = DownloadsActivity.bar(activity);
        bar.setMax(100);
        Sheet waiting = new Sheet(activity).head(files.get(0).icon(), files.get(0).name(), activity.getString(R.string.fetching)).add(bar, 4).add(percent, 6)
                .whenCancelled(() -> cancelled.set(true));
        waiting.buttons(R.string.cancel, () -> cancelled.set(true), 0).show();
        new Thread(() -> {
            String failure = null;
            ArrayList<Uri> uris = new ArrayList<>();

            try {
                File folder = new File(activity.getCacheDir(), "opened");
                empty(folder); // the cache holds one request at a time

                for (int i = 0; i < files.size() && !cancelled.get(); i++) {
                    int before = 100 * i / files.size();
                    File own = new File(folder, String.valueOf(i)); // two files can share a name
                    own.mkdirs();
                    File copy = fetch(own, server, files.get(i), cancelled, part -> activity.runOnUiThread(() -> {
                        int all = before + part / files.size();
                        bar.setProgress(all);
                        percent.setText(activity.getString(R.string.percent, all));
                    }));
                    uris.add(FileProvider.getUriForFile(activity, activity.getPackageName() + ".files", copy));
                }
            } catch (IOException e) {
                Log.w(TAG, "not fetched", e);
                failure = e instanceof Server.Refusal ? e.getMessage() : activity.getString(R.string.transfer_failed);
            }
            String message = failure;
            activity.runOnUiThread(() -> {
                if (activity.isDestroyed() || cancelled.get()) {
                    return;
                }
                waiting.dismiss();

                if (message != null) {
                    Toast.makeText(activity, message, Toast.LENGTH_LONG).show();
                } else {
                    ready.accept(uris);
                }
            });
        }).start();
    }

    private static void empty(File folder) {
        File[] old = folder.listFiles();

        if (old == null) {
            return;
        }

        for (File one : old) {
            empty(one);
            one.delete();
        }
    }

    /** Incomplete when cancelled. */
    private static File fetch(File folder, Server server, RemoteFile file, AtomicBoolean cancelled, IntConsumer percent) throws IOException {
        File copy = new File(folder, file.name());

        try (OutputStream out = new FileOutputStream(copy)) {
            String version = "";

            for (long at = 0, size = 1; at < size && !cancelled.get(); ) {
                Server.Piece piece = server.readNow("read", file.json().put("offset", at).put("version", version));
                size = piece.about().optLong("size");
                version = piece.about().optString("version");
                out.write(piece.bytes());
                at += piece.bytes().length;

                if (size > 0) {
                    percent.accept((int) (100 * at / size));
                }
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return copy;
    }
}
