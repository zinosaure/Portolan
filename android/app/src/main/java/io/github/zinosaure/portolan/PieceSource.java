package io.github.zinosaure.portolan;

import android.content.Context;
import android.net.Uri;

import androidx.media3.common.C;
import androidx.media3.common.PlaybackException;
import androidx.media3.datasource.BaseDataSource;
import androidx.media3.datasource.DataSourceException;
import androidx.media3.datasource.DataSpec;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;

/**
 * Lets the player read files and conversions of the server. Pieces start small, so that playing begins quickly, then grow,
 * and the next one is asked for while the current one plays: the distance only counts once.
 */
final class PieceSource extends BaseDataSource {
    private static final int FIRST = 256 << 10, LARGEST = 4 << 20;
    private static final ExecutorService ahead = Executors.newCachedThreadPool();
    private static final Map<String, byte[]> playlists = new ConcurrentHashMap<>();

    private final Context context;
    private Server server; // the one of what is being read
    private Uri uri;
    private JSONObject request;
    private byte[] current = new byte[0];
    private int used;
    private long next, end; // position of the next piece to ask for, and where to stop
    private int pieceSize;
    private Future<Server.Piece> coming;
    private String version = "";
    private boolean opened;

    PieceSource(Context context) {
        super(true);
        this.context = context;
    }

    /** The address of a conversion, for the player to read as any HLS stream. */
    static Uri playlist(Server server, JSONObject conversion) {
        int count = conversion.optInt("count"), seconds = conversion.optInt("segment");
        double left = conversion.optDouble("duration");
        StringBuilder list = new StringBuilder("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:" + seconds + "\n");

        for (int i = 0; i < count; i++, left -= seconds) {
            list.append("#EXTINF:").append(Math.min(seconds, left)).append(",\n").append(i).append(".ts\n");
        }
        String id = conversion.optString("id");
        playlists.clear(); // one at a time
        playlists.put(id, list.append("#EXT-X-ENDLIST\n").toString().getBytes(StandardCharsets.UTF_8));

        return Uri.parse("portolan://convert/" + server.id + "/" + id + "/index.m3u8");
    }

    @Override
    public long open(DataSpec spec) throws IOException {
        uri = spec.uri;
        transferInitializing(spec);
        current = new byte[0];
        used = 0;
        coming = null;
        version = "";

        if ("convert".equals(uri.getAuthority())) {
            String id = uri.getPathSegments().get(1), name = uri.getLastPathSegment();
            server = Server.of(context, uri.getPathSegments().get(0));

            if (name.endsWith(".m3u8")) {
                current = playlists.get(id);

                if (current == null) {
                    throw new IOException("unknown conversion");
                }
            } else {
                request = new JSONObject();
                put("convert", id);
                put("offset", Integer.parseInt(name.substring(0, name.indexOf('.'))));
                current = server.readNow("segment", request).bytes();
            }
            used = (int) Math.min(spec.position, current.length);
            next = end = 0;
            opened = true;
            transferStarted(spec);

            return spec.length != C.LENGTH_UNSET ? spec.length : current.length - used;
        }

        RemoteFile file = RemoteFile.of(uri);
        server = Server.of(context, file.server());
        request = file.json();
        next = spec.position;
        pieceSize = FIRST;
        end = Long.MAX_VALUE;
        Server.Piece first = fetch(spec.position, spec.length == C.LENGTH_UNSET ? FIRST : (int) Math.min(FIRST, spec.length));
        long size = first.about().optLong("size");

        if (spec.position > size) {
            throw new DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE);
        }
        version = first.about().optString("version");
        end = spec.length == C.LENGTH_UNSET ? size : Math.min(size, spec.position + spec.length);
        take(first);
        opened = true;
        transferStarted(spec);

        return end - spec.position;
    }

    private void put(String name, Object value) {
        try {
            request.put(name, value);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private Server.Piece fetch(long at, int size) throws IOException {
        JSONObject asked;

        try {
            asked = new JSONObject(request.toString()).put("offset", at).put("limit", size).put("version", version);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return server.readNow("read", asked);
    }

    private void take(Server.Piece piece) {
        current = piece.bytes();
        used = 0;
        next += current.length;
        coming = null;

        if (next >= end) {
            return;
        }
        pieceSize = Math.min(2 * pieceSize, LARGEST);
        long at = next;
        int size = (int) Math.min(pieceSize, end - next);
        coming = ahead.submit(() -> fetch(at, size));
    }

    @Override
    public int read(byte[] buffer, int offset, int length) throws IOException {
        if (length == 0) {
            return 0;
        }

        if (used == current.length) {
            if (coming == null) {
                return C.RESULT_END_OF_INPUT;
            }
            Server.Piece piece;

            try {
                piece = coming.get();
            } catch (ExecutionException e) {
                throw e.getCause() instanceof IOException cause ? cause : new IOException(e.getCause());
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();

                throw new IOException(e);
            }

            if (piece.bytes().length == 0) {
                return C.RESULT_END_OF_INPUT;
            }
            take(piece);
        }
        int count = Math.min(length, current.length - used);
        System.arraycopy(current, used, buffer, offset, count);
        used += count;
        bytesTransferred(count);

        return count;
    }

    @Override
    public Uri getUri() {
        return uri;
    }

    @Override
    public void close() {
        uri = null;

        if (coming != null) {
            coming.cancel(true);
        }
        coming = null;
        current = new byte[0];
        used = 0;

        if (opened) {
            opened = false;
            transferEnded();
        }
    }
}
