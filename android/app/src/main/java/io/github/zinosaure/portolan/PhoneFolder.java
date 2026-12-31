package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.MediaStore;

import java.io.IOException;

/** Where files go on this phone: its downloads, or a folder chosen on Android's own screen, a memory card included. */
record PhoneFolder(String tree) { // empty for the downloads
    private static final String KEY = "folder";

    /** The last one chosen. */
    static PhoneFolder last(Context context) {
        String tree = context.getSharedPreferences("phone", Context.MODE_PRIVATE).getString(KEY, "");
        boolean allowed = context.getContentResolver().getPersistedUriPermissions().stream().anyMatch(one -> one.isWritePermission() && one.getUri().toString().equals(tree));

        return new PhoneFolder(allowed ? tree : "");
    }

    static void keep(Context context, Uri tree) {
        if (tree != null) {
            context.getContentResolver().takePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
        }
        context.getSharedPreferences("phone", Context.MODE_PRIVATE).edit().putString(KEY, tree == null ? "" : tree.toString()).apply();
    }

    String label(Context context) {
        if (tree.isEmpty()) {
            return context.getString(R.string.phone_downloads);
        }
        String[] parts = DocumentsContract.getTreeDocumentId(Uri.parse(tree)).split(":", 2); // "primary:Films/2026"
        String path = parts.length > 1 ? parts[1] : parts[0];

        return parts[0].equals("primary") || parts.length < 2 ? path : context.getString(R.string.memory_card, path);
    }

    /** What shows the folder, and changes it. */
    static Ui.Row row(Activity activity) {
        Ui.Row row = new Ui.Row(activity).fill(R.drawable.folder, last(activity).label(activity), activity.getString(R.string.change_folder));
        row.setBackground(Ui.outlined(activity, Look.radius(activity)));
        row.setOnClickListener(view -> {
            Runnable show = () -> row.title.setText(last(activity).label(activity));
            Runnable choose = () -> ChooseFolderActivity.open(activity, show);

            if (last(activity).tree.isEmpty()) {
                choose.run();

                return;
            }
            new Sheet(activity).head(R.string.where_phone)
                    .choice(R.drawable.download, activity.getString(R.string.phone_downloads), "", false, () -> {
                        keep(activity, null);
                        show.run();
                    })
                    .choice(R.drawable.folder, activity.getString(R.string.other_folder), "", false, choose).show();
        });

        return row;
    }

    /** Which folder, then goes. */
    static void ask(Activity activity, String about, Runnable go, Runnable cancelled) {
        Sheet sheet = new Sheet(activity).head(R.drawable.phone, activity.getString(R.string.to_phone), about);
        sheet.add(row(activity), 10);
        sheet.add(Ui.primary(activity, R.string.download, () -> {
            sheet.dismiss();
            go.run();
        }), 12);
        sheet.whenCancelled(cancelled).show();
    }

    interface Filling {
        void fill(ParcelFileDescriptor file) throws IOException;
    }

    /** Fills a new file, which has its name once it is whole. Says where it is. */
    Uri write(Context context, String name, String type, Filling filling) throws IOException {
        ContentResolver files = context.getContentResolver();

        if (tree.isEmpty()) {
            ContentValues values = new ContentValues();
            values.put(MediaStore.Downloads.DISPLAY_NAME, name);
            values.put(MediaStore.Downloads.MIME_TYPE, type);
            values.put(MediaStore.Downloads.IS_PENDING, 1);
            Uri file = files.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
            fill(files, file, filling, () -> files.delete(file, null, null));
            values.clear();
            values.put(MediaStore.Downloads.IS_PENDING, 0);
            files.update(file, values, null, null);

            return file;
        }
        Uri folder = Uri.parse(tree);
        Uri made;

        try { // with a type of its own, Android would add an extension
            made = DocumentsContract.createDocument(files, DocumentsContract.buildDocumentUriUsingTree(folder, DocumentsContract.getTreeDocumentId(folder)),
                    "application/octet-stream", name + ".part");
        } catch (IOException | RuntimeException e) {
            throw new Lost(e);
        }

        if (made == null) {
            throw new Lost(null);
        }
        fill(files, made, filling, () -> {
            try {
                DocumentsContract.deleteDocument(files, made);
            } catch (IOException gone) {
                // the folder went away with it
            }
        });
        Uri named = DocumentsContract.renameDocument(files, made, name);

        return named == null ? made : named;
    }

    private static void fill(ContentResolver files, Uri file, Filling filling, Runnable undo) throws IOException {
        try (ParcelFileDescriptor opened = files.openFileDescriptor(file, "rw")) {
            filling.fill(opened);
        } catch (IOException | RuntimeException e) {
            undo.run();

            throw e;
        }
    }

    /** The folder cannot be written to any more. */
    static final class Lost extends IOException {
        Lost(Exception cause) {
            super("folder lost", cause);
        }
    }

    /** Android's own screen, and back. */
    static Intent picker(Context context) {
        String last = last(context).tree;
        // Its own first choice is the downloads, which it then refuses to give.
        Uri from = last.isEmpty() ? DocumentsContract.buildDocumentUri("com.android.externalstorage.documents", "primary:")
                : DocumentsContract.buildDocumentUriUsingTree(Uri.parse(last), DocumentsContract.getTreeDocumentId(Uri.parse(last)));

        return new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).putExtra(DocumentsContract.EXTRA_INITIAL_URI, from).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION
                | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
    }
}
