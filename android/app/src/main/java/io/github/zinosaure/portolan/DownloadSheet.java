package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.text.format.Formatter;
import android.util.Log;
import android.widget.EditText;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.mozilla.geckoview.WebResponse;

import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Map;
import java.util.TreeMap;

/** Asks where an intercepted file should go: the server, or this phone. */
final class DownloadSheet {
    private static final String TAG = "PortolanDownload";

    private final Activity activity;
    private Server server;
    private final String url;
    private final InputStream body; // null for a link that was not opened
    private final JSONObject request; // {method, headers} from the bridge, or null
    private final Map<String, String> headers = new TreeMap<>(String.CASE_INSENSITIVE_ORDER);
    private final Video video; // null for a file
    private final String title;
    private Server.Folder folder;
    private int height; // of the video, 0 for the best
    private boolean sound; // only that of the video
    private EditText name;
    private boolean decided;

    DownloadSheet(Activity activity, Server server, WebResponse response, JSONObject request) {
        this(activity, server, response.uri, response.body, request);
        headers.putAll(response.headers);
    }

    DownloadSheet(Activity activity, Server server, Video video, String title, boolean sound, JSONObject request) {
        this(activity, server, video.url(), null, request, video, title);
        this.sound = sound && !video.audio(); // a song is taken as it is: there is no picture to leave out
    }

    DownloadSheet(Activity activity, Server server, String url, InputStream body, JSONObject request) {
        this(activity, server, url, body, request, null, null);
    }

    private DownloadSheet(Activity activity, Server server, String url, InputStream body, JSONObject request, Video video, String title) {
        this.video = video;
        this.title = title;
        this.activity = activity;
        this.server = server;
        this.url = url;
        this.body = body;
        this.request = request;
        folder = server.lastFolder();
    }

    /** The server first, in the folder of the last download; this phone is the other way. */
    void show() {
        if (activity.isFinishing()) {
            close();

            return;
        }
        boolean toPc = server.paired() && repeatable();
        // A platform like YouTube sends its videos in ways that only the tool of a server knows.
        boolean here = body != null || repeatable() && (video == null || !video.site());

        name = Ui.field(activity, video != null ? title + video.extension(sound) : body == null ? "" : fileName(), activity.getString(R.string.name_from_site)); // empty: the server takes that one
        String site = url.startsWith("http") ? Uri.parse(url).getHost() : null;
        Sheet sheet = new Sheet(activity).head(video == null ? R.drawable.download : sound || video.audio() ? R.drawable.music : R.drawable.video_down,
                activity.getString(video == null ? R.string.download : sound || video.audio() ? R.string.download_sound : R.string.download_video),
                site == null ? size() : size() + " · " + site)
                .add(name, 4);

        if (toPc) {
            if (Server.all(activity).size() > 1) {
                Ui.Row which = new Ui.Row(activity).fill(R.drawable.pc, server.name(), activity.getString(R.string.change_server));
                which.setBackground(Ui.outlined(activity, Look.radius(activity)));
                which.setOnClickListener(view -> Servers.ask(activity, R.string.which_server, chosen -> {
                    decided = true; // the same file, with another sheet
                    sheet.dismiss();
                    decided = false;
                    server = chosen;
                    folder = server.lastFolder();
                    height = 0;
                    show();
                }, () -> { }));
                sheet.add(which, 10);
            }
            Ui.Row where = new Ui.Row(activity);
            where.setBackground(Ui.outlined(activity, Look.radius(activity)));
            show(where);
            where.setOnClickListener(view -> new FolderPicker(activity, server, picked -> {
                folder = picked;
                show(where);
            }).withClouds().showRoots());
            sheet.add(where, 10);

            if (video != null && (video.stream() || video.site())) {
                askQuality(sheet);
            }
            sheet.add(Ui.primary(activity, R.string.to_pc, () -> {
                decided = true;
                sheet.dismiss();
                toPc();
            }), 10);
        } else if (server.paired() || !here) {
            sheet.add(Ui.text(activity, activity.getString(here ? R.string.phone_only : R.string.site_needs_server), 15, R.attr.look_muted, 400), 10);
        } else if (video != null && video.stream() && !sound) {
            askQualityHere(sheet);
        }

        if (here) {
            Runnable go = body != null ? this::toPhone : this::fromPhone;
            Runnable keep = () -> {
                decided = true;
                sheet.dismiss();

                if (toPc) { // where, first: this sheet only said where on the server
                    PhoneFolder.ask(activity, name.getText().toString().trim(), go, this::close);
                } else {
                    go.run();
                }
            };

            if (!toPc) {
                sheet.add(PhoneFolder.row(activity), 10);
            }
            sheet.add(toPc ? Ui.secondary(activity, R.string.to_phone, keep) : Ui.primary(activity, R.string.to_phone, keep), 10);
        }
        sheet.setOnDismissListener(dialog -> {
            if (!decided) {
                close();
            }
        });
        sheet.show();
    }

    private void show(Ui.Row where) {
        where.fill(R.drawable.folder, folder.place(activity), activity.getString(R.string.change_folder));
    }

    /** Whether the server can ask for the same thing again: not a form, nor a file built inside the page. */
    private boolean repeatable() {
        return url.matches("(?i)https?://.*") && (request == null || request.optString("method").equals("GET"));
    }

    private Ui.Row quality(Sheet sheet) {
        Ui.Row quality = new Ui.Row(activity).fill(R.drawable.settings, activity.getString(R.string.quality), activity.getString(R.string.loading));
        quality.setBackground(Ui.outlined(activity, Look.radius(activity)));
        quality.detail.setSingleLine(false);
        sheet.add(quality, 8);

        return quality;
    }

    /** The best first. */
    private void offer(Ui.Row quality, int[] heights) {
        if (heights.length == 0) {
            quality.fill(R.drawable.settings, activity.getString(R.string.quality), activity.getString(R.string.only_quality));

            return;
        }
        Runnable tell = () -> quality.fill(R.drawable.settings, activity.getString(R.string.quality), height == 0
                ? activity.getString(R.string.best_quality, heights[0]) : height + "p");
        tell.run();
        quality.end(Ui.chevron(activity));
        quality.setOnClickListener(view -> {
            Sheet choice = new Sheet(activity).head(R.string.quality);

            for (int i = 0; i < heights.length; i++) {
                int wanted = i == 0 ? 0 : heights[i];
                choice.choice(R.drawable.video, heights[i] + "p", "", height == wanted, () -> {
                    height = wanted;
                    tell.run();
                });
            }
            choice.show();
        });
    }

    /** Without a server, this phone reads the list itself. */
    private void askQualityHere(Sheet sheet) {
        Ui.Row quality = quality(sheet);
        new Thread(() -> {
            int[] heights = new int[0];

            try {
                heights = new Web(url, sentHeaders(), Exits.route()).heights();
            } catch (IOException | JSONException e) {
                Log.i(TAG, "list not read: " + e);
            }
            int[] found = heights;
            activity.runOnUiThread(() -> offer(quality, found));
        }).start();
    }

    /** The server reads the list of the video: which qualities there are, or why it cannot be had. */
    private void askQuality(Sheet sheet) {
        Ui.Row quality = quality(sheet);
        JSONObject question = new JSONObject();

        try {
            Exits.mark(question).put("url", url).put("site", video.site()).put("headers", sentHeaders());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        server.<JSONObject>call("video", question, answer -> {
            // The platform knows the title better than the page around.
            String known = answer.optString("title");

            if (!known.isEmpty() && name.getText().toString().equals(title + video.extension(sound))) {
                name.setText(known + video.extension(sound));
            }

            if (sound) {
                sheet.remove(quality);

                return;
            }
            JSONArray found = answer.optJSONArray("heights");
            int[] heights = new int[found == null ? 0 : found.length()];

            for (int i = 0; i < heights.length; i++) {
                heights[i] = found.optInt(i);
            }
            offer(quality, heights);
        }, error -> {
            quality.fill(R.drawable.info, activity.getString(R.string.not_possible), error);
            quality.detail.setTextColor(Look.color(activity, R.attr.look_warn));
        });
    }

    private JSONObject sentHeaders() throws JSONException {
        JSONObject sent = new JSONObject();
        JSONArray captured = request == null ? new JSONArray() : request.getJSONArray("headers");

        for (int i = 0; i < captured.length(); i++) {
            sent.put(captured.getJSONArray(i).getString(0), captured.getJSONArray(i).getString(1));
        }

        if (video != null && video.site() && !video.page().isEmpty()) {
            sent.put("Referer", video.page());
        }

        return sent;
    }

    private String size() {
        if (sound || video != null && video.size() == 0) {
            return activity.getString(sound ? R.string.sound_only : R.string.size_later);
        }

        if (video != null) {
            return Formatter.formatShortFileSize(activity, video.size());
        }

        try {
            return Formatter.formatShortFileSize(activity, Long.parseLong(headers.getOrDefault("Content-Length", "")));
        } catch (NumberFormatException e) {
            return activity.getString(R.string.unknown_size);
        }
    }

    private String fileName() {
        return Web.name(headers.get("Content-Disposition"), url);
    }

    private void toPc() {
        close(); // cancels the transfer to the phone
        JSONObject order = folder.json();

        try {
            Exits.mark(order).put("url", url).put("name", name.getText().toString().trim())
                    .put("type", headers.getOrDefault("Content-Type", "")).put("headers", sentHeaders())
                    .put("stream", video != null && video.stream()).put("site", video != null && video.site())
                    .put("sound", sound).put("height", height);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        CodeDialog.<JSONObject>call(activity, server, "add", order,
                job -> {
                    server.setLastFolder(server.folder(job.optString("root"), job.optString("dir")));
                    DownloadWatcher.watch(activity, server, job.optString("id"));
                    toast(activity, activity.getString(R.string.sent, job.optString("name")));
                },
                error -> {
                    if (!activity.isFinishing()) {
                        Sheet.say(activity, activity.getString(R.string.not_sent), error);
                    }
                });
    }

    /** Fetched anew from here, in the background. */
    private void fromPhone() {
        try {
            PhoneTransfers.save(activity, new Web.Order(url, sentHeaders(), name.getText().toString().trim(), video != null && video.stream(), sound, height, Exits.route()));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        toast(activity, activity.getString(R.string.saving));
    }

    /** What the browser is receiving already. */
    private void toPhone() {
        Context context = activity.getApplicationContext();
        PhoneFolder to = PhoneFolder.last(context);
        String called = name.getText().toString().trim();
        long size = Web.length(headers.get("Content-Length"));
        String id = Exchanges.add(context, Exchanges.WEB, called, size, to.label(context), null);
        Exchanges.change(context, id, one -> one.put("state", "running"));
        toast(context, context.getString(R.string.saving));
        new Thread(() -> {
            int message = R.string.saved;

            try {
                Uri file = to.write(context, called, headers.getOrDefault("Content-Type", "application/octet-stream").split(";")[0], opened -> {
                    try (InputStream in = body; OutputStream out = new FileOutputStream(opened.getFileDescriptor())) {
                        byte[] buffer = new byte[65536];
                        long at = 0;

                        for (int n; (n = in.read(buffer)) > 0; ) {
                            out.write(buffer, 0, n);
                            at += n;
                            Exchanges.progress(id, at, size);

                            if (Exchanges.get(context, id) == null) {
                                throw new IOException("cancelled");
                            }
                        }
                    }
                });
                Exchanges.change(context, id, one -> one.put("state", "done").put("uri", file.toString()).put("type", RemoteFile.type(called)));
            } catch (IOException e) {
                Log.w(TAG, "saving on the phone", e);
                message = R.string.transfer_failed;
                Exchanges.change(context, id, one -> one.put("state", "failed")
                        .put("error", context.getString(e instanceof PhoneFolder.Lost ? R.string.folder_lost : R.string.connection_lost)));
            }
            String text = context.getString(message);
            new Handler(Looper.getMainLooper()).post(() -> toast(context, text));
        }).start();
    }

    private void close() {
        try {
            if (body != null) {
                body.close();
            }
        } catch (IOException e) {
            Log.w(TAG, "closing the response", e);
        }
    }

    private static void toast(Context context, String message) {
        Toast.makeText(context, message, Toast.LENGTH_LONG).show();
    }
}
