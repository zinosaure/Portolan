package io.github.zinosaure.portolan;

import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.util.Log;

import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.Objects;

/** Gecko needs a real file to send, where Android's picker only gives an address: the choice goes through the cache. */
final class Uploads {
    private static final String TAG = "PortolanUploads";

    /** Call off the UI thread. Files that cannot be read are left out. */
    static Uri[] copy(Context context, Uri[] chosen) {
        return Arrays.stream(chosen).map(uri -> copy(context, uri)).filter(Objects::nonNull).toArray(Uri[]::new);
    }

    private static Uri copy(Context context, Uri uri) {
        try {
            File folder = folder(context);
            folder.mkdirs();
            File file = new File(Files.createTempDirectory(folder.toPath(), "").toFile(), name(context, uri));

            try (InputStream in = context.getContentResolver().openInputStream(uri)) {
                Files.copy(in, file.toPath());
            }

            return Uri.fromFile(file);
        } catch (IOException | RuntimeException e) { // providers throw what they like
            Log.w(TAG, "file not readable", e);

            return null;
        }
    }

    private static String name(Context context, Uri uri) {
        String name = null;

        try (Cursor row = context.getContentResolver().query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (row != null && row.moveToFirst()) {
                name = row.getString(0);
            }
        }
        name = name == null ? "" : name.replaceAll("[/\\x00]", "_");

        return name.isEmpty() || name.equals(".") || name.equals("..") ? "file" : name;
    }

    /** What the last run left behind. */
    static void clear(Context context) {
        delete(folder(context));
    }

    private static File folder(Context context) {
        return new File(context.getCacheDir(), "uploads");
    }

    private static void delete(File file) {
        File[] inside = file.listFiles();

        if (inside != null) {
            for (File one : inside) {
                delete(one);
            }
        }
        file.delete();
    }
}
