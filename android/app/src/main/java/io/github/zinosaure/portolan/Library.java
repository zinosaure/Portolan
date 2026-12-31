package io.github.zinosaure.portolan;

import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.sqlite.SQLiteDatabase;
import android.database.sqlite.SQLiteOpenHelper;

import java.util.ArrayList;
import java.util.List;

/** History and bookmarks. */
final class Library extends SQLiteOpenHelper {
    static final String HISTORY = "history", BOOKMARKS = "bookmarks";

    /** Folder: of the bookmarks, or nothing. */
    record Page(String url, String title, String folder) {
        /** What an auto-complete field shows once picked. */
        @Override
        public String toString() {
            return url;
        }
    }

    Library(Context context) {
        super(context, "library.db", null, 2);
    }

    @Override
    public void onCreate(SQLiteDatabase db) {
        for (String table : new String[]{HISTORY, BOOKMARKS}) {
            db.execSQL("CREATE TABLE " + table + " (url TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '',"
                    + " at INTEGER NOT NULL, visits INTEGER NOT NULL DEFAULT 1)");
            db.execSQL("CREATE INDEX " + table + "_at ON " + table + " (at)");
        }
        onUpgrade(db, 1, 2);
    }

    @Override
    public void onUpgrade(SQLiteDatabase db, int from, int to) {
        db.execSQL("ALTER TABLE bookmarks ADD COLUMN folder TEXT NOT NULL DEFAULT ''");
    }

    void visit(String url) {
        getWritableDatabase().execSQL("INSERT INTO history (url, at) VALUES (?, ?)"
                + " ON CONFLICT (url) DO UPDATE SET at = excluded.at, visits = visits + 1",
                new Object[]{url, System.currentTimeMillis()});
    }

    void title(String url, String title) {
        ContentValues values = new ContentValues();
        values.put("title", title);
        getWritableDatabase().update(HISTORY, values, "url = ?", new String[]{url});
    }

    void bookmark(String url, String title) {
        ContentValues values = new ContentValues();
        values.put("url", url);
        values.put("title", title);
        values.put("at", System.currentTimeMillis());
        getWritableDatabase().insertWithOnConflict(BOOKMARKS, null, values, SQLiteDatabase.CONFLICT_REPLACE);
    }

    void arrange(String url, String title, String folder) {
        ContentValues values = new ContentValues();
        values.put("title", title);
        values.put("folder", folder);
        getWritableDatabase().update(BOOKMARKS, values, "url = ?", new String[]{url});
    }

    boolean has(String table, String url) {
        try (Cursor row = getReadableDatabase().query(table, null, "url = ?", new String[]{url}, null, null, null)) {
            return row.moveToFirst();
        }
    }

    void remove(String table, String url) {
        getWritableDatabase().delete(table, "url = ?", new String[]{url});
    }

    void clearHistory() {
        getWritableDatabase().delete(HISTORY, null, null);
    }

    List<Page> all(String table) {
        return read("SELECT url, title, " + (table.equals(BOOKMARKS) ? "folder" : "''") + " FROM " + table + " ORDER BY at DESC LIMIT 1000");
    }

    /** Bookmarks first, with the name one gave them, then the pages visited most. */
    List<Page> search(String text) {
        String like = "%" + text.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%";

        return read("SELECT url, coalesce(max(CASE WHEN marked THEN title END), max(title)), '' FROM (SELECT url, title, 1 marked, visits FROM bookmarks"
                + " UNION ALL SELECT url, title, 0, visits FROM history)"
                + " WHERE url LIKE ?1 ESCAPE '\\' OR title LIKE ?1 ESCAPE '\\'"
                + " GROUP BY url ORDER BY max(marked) DESC, max(visits) DESC LIMIT 6", like);
    }

    private List<Page> read(String sql, String... arguments) {
        List<Page> pages = new ArrayList<>();

        try (Cursor rows = getReadableDatabase().rawQuery(sql, arguments)) {
            while (rows.moveToNext()) {
                pages.add(new Page(rows.getString(0), rows.getString(1), rows.getString(2)));
            }
        }

        return pages;
    }
}
