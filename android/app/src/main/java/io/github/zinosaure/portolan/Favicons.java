package io.github.zinosaure.portolan;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.BitmapShader;
import android.graphics.Canvas;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.graphics.Shader;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;

import org.mozilla.geckoview.GeckoRuntime;
import org.mozilla.geckoview.GeckoWebExecutor;
import org.mozilla.geckoview.WebRequest;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

/** The little pictures of the sites, one for each host, kept for the lists. UI thread only, but for the work. */
final class Favicons {
    private static final String TAG = "PortolanFavicons";
    private static final int SIDE = 96, MOST = 1 << 20;

    private final File folder;
    private final GeckoWebExecutor web;
    private final ExecutorService work = Executors.newSingleThreadExecutor();
    private final Handler ui = new Handler(Looper.getMainLooper());
    // For all the screens: what the browser learns is seen on the home too.
    private static final Map<String, Bitmap> known = new HashMap<>();
    private static final Set<String> missing = new HashSet<>();

    /** Without the browser, those it has already. */
    Favicons(Context context, GeckoRuntime runtime) {
        folder = new File(context.getFilesDir(), "favicons");
        folder.mkdirs();
        web = runtime == null ? null : new GeckoWebExecutor(runtime);
    }

    private static String host(String url) {
        String host = url == null ? null : Uri.parse(url).getHost();

        return host == null ? "" : host.replaceFirst("^www\\.", "");
    }

    private File file(String host) {
        return new File(folder, Uri.encode(host) + ".png");
    }

    /** Null when the site has none, or was never visited. */
    Bitmap of(String url) {
        String host = host(url);

        if (host.isEmpty() || missing.contains(host)) {
            return null;
        }
        Bitmap icon = known.get(host);

        if (icon == null) {
            icon = BitmapFactory.decodeFile(file(host).getPath());

            if (icon == null) {
                missing.add(host);
            } else {
                known.put(host, icon);
            }
        }

        return icon;
    }

    /** Fetched through the browser's own network, without cookies. A private tab leaves no trace of it. */
    void learn(Tab tab, String address) {
        String host = host(tab.url);

        if (tab.secret || host.isEmpty() || !address.matches("(?i)https?://.*")) {
            return;
        }

        if (System.currentTimeMillis() - file(host).lastModified() < TimeUnit.DAYS.toMillis(7)) {
            return;
        }
        web.fetch(new WebRequest(address), GeckoWebExecutor.FETCH_FLAGS_ANONYMOUS).accept(answer -> {
            if (answer == null || answer.statusCode != 200 || answer.body == null) {
                return;
            }
            work.execute(() -> {
                Bitmap icon = null;

                try (InputStream body = answer.body) {
                    byte[] data = body.readNBytes(MOST);
                    icon = round(BitmapFactory.decodeByteArray(data, 0, data.length));

                    if (icon != null) {
                        try (OutputStream out = new FileOutputStream(file(host))) {
                            icon.compress(Bitmap.CompressFormat.PNG, 100, out);
                        }
                    }
                } catch (IOException e) {
                    Log.w(TAG, "not kept", e);
                }
                Bitmap found = icon;

                if (found != null) {
                    ui.post(() -> {
                        missing.remove(host);
                        known.put(host, found);
                    });
                }
            });
        }, error -> Log.i(TAG, "no icon for " + host));
    }

    private static Bitmap round(Bitmap icon) {
        if (icon == null || icon.getWidth() == 0 || icon.getHeight() == 0) {
            return null;
        }
        Bitmap out = Bitmap.createBitmap(SIDE, SIDE, Bitmap.Config.ARGB_8888);
        Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.FILTER_BITMAP_FLAG);
        BitmapShader shader = new BitmapShader(icon, Shader.TileMode.CLAMP, Shader.TileMode.CLAMP);
        Matrix fit = new Matrix();
        fit.setScale((float) SIDE / icon.getWidth(), (float) SIDE / icon.getHeight());
        shader.setLocalMatrix(fit);
        paint.setShader(shader);
        new Canvas(out).drawRoundRect(0, 0, SIDE, SIDE, SIDE / 5f, SIDE / 5f, paint);

        return out;
    }

    void clear() {
        known.clear();
        File[] all = folder.listFiles();

        if (all != null) {
            for (File one : all) {
                one.delete();
            }
        }
    }
}
