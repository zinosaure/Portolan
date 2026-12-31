package io.github.zinosaure.portolan;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;

import androidx.media3.common.MediaItem;
import androidx.media3.common.MimeTypes;
import androidx.media3.common.util.Clock;
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory;
import androidx.media3.exoplayer.trackselection.DefaultTrackSelector;
import androidx.media3.transformer.Composition;
import androidx.media3.transformer.DefaultDecoderFactory;
import androidx.media3.transformer.EditedMediaItem;
import androidx.media3.transformer.ExoPlayerAssetLoader;
import androidx.media3.transformer.ExportException;
import androidx.media3.transformer.ExportResult;
import androidx.media3.transformer.ProgressHolder;
import androidx.media3.transformer.Transformer;

import java.io.File;
import java.io.IOException;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.function.BooleanSupplier;
import java.util.function.IntConsumer;

/** Puts a video sent in pieces together, or takes the sound out of one, on this phone. Nothing is converted: it is only packed anew. */
final class VideoMaker {
    private final Handler ui = new Handler(Looper.getMainLooper()); // the library wants one thread with a loop
    private final CountDownLatch ended = new CountDownLatch(1);
    private Transformer transformer;
    private ExportException failure;

    /** Returns once the file is made. The progress goes up to 100. */
    static void make(Context context, Web web, Web.Order order, File to, IntConsumer progress, BooleanSupplier cancelled) throws IOException {
        VideoMaker maker = new VideoMaker();
        maker.ui.post(() -> maker.start(context, web, order, to));
        ProgressHolder at = new ProgressHolder();

        try {
            while (!maker.ended.await(700, TimeUnit.MILLISECONDS)) {
                if (cancelled.getAsBoolean()) {
                    throw new IOException("cancelled");
                }
                maker.ui.post(() -> {
                    if (maker.ended.getCount() > 0 && maker.transformer.getProgress(at) == Transformer.PROGRESS_STATE_AVAILABLE) {
                        progress.accept(at.progress);
                    }
                });
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();

            throw new IOException(e);
        } finally {
            maker.ui.post(() -> {
                if (maker.ended.getCount() > 0) {
                    maker.transformer.cancel();
                }
            });
        }

        if (maker.failure != null) {
            throw new IOException(maker.failure);
        }
    }

    private void start(Context context, Web web, Web.Order order, File to) {
        DefaultMediaSourceFactory sources = new DefaultMediaSourceFactory(() -> new Web.Source(web));
        ExoPlayerAssetLoader.Factory loader = new ExoPlayerAssetLoader.Factory(context, new DefaultDecoderFactory.Builder(context).build(), Clock.DEFAULT, sources,
                around -> {
                    DefaultTrackSelector.Parameters.Builder wanted = new DefaultTrackSelector.Parameters.Builder()
                            .setForceHighestSupportedBitrate(true).setExceedRendererCapabilitiesIfNecessary(true);

                    return new DefaultTrackSelector(around, order.height() > 0
                            ? wanted.setMaxVideoSize(Integer.MAX_VALUE, order.height()).setExceedVideoConstraintsIfNecessary(true).build() : wanted.build());
                }, null, null); // its own measures, and its own way to load ahead
        transformer = new Transformer.Builder(context).setAssetLoaderFactory(loader).addListener(new Transformer.Listener() {
            @Override
            public void onCompleted(Composition made, ExportResult result) {
                ended.countDown();
            }

            @Override
            public void onError(Composition made, ExportResult result, ExportException error) {
                failure = error;
                ended.countDown();
            }
        }).build();
        MediaItem.Builder item = new MediaItem.Builder().setUri(order.url());

        if (order.stream()) {
            item.setMimeType(MimeTypes.APPLICATION_M3U8); // the address does not always say so
        }
        transformer.start(new EditedMediaItem.Builder(item.build()).setRemoveVideo(order.sound()).build(), to.getPath());
    }
}
