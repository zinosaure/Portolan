package io.github.zinosaure.portolan;

import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioTrack;
import android.media.MediaCodec;
import android.media.MediaFormat;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Log;
import android.view.Surface;

import java.io.IOException;
import java.nio.ByteBuffer;
import java.util.ArrayDeque;
import java.util.Arrays;
import java.util.Queue;

/** Turns what an application sends into pictures on a surface and into sound, as soon as it is there: nothing waits to be on time. */
final class Film {
    private static final String TAG = "PortolanFilm";

    /** One decoder, fed by whoever has something and emptied at once. */
    private static final class Decoder extends MediaCodec.Callback {
        private final HandlerThread thread;
        private final MediaCodec codec;
        private final Queue<Integer> free = new ArrayDeque<>();
        private final Queue<byte[]> waiting = new ArrayDeque<>();
        private final AudioTrack speaker; // null for the pictures
        private long count;
        private final Runnable broken;
        private boolean gone, lost;

        Decoder(MediaFormat format, Surface surface, AudioTrack speaker, Runnable broken) throws IOException {
            this.speaker = speaker;
            this.broken = broken;
            codec = MediaCodec.createDecoderByType(format.getString(MediaFormat.KEY_MIME));
            thread = new HandlerThread("film");
            thread.start();
            codec.setCallback(this, new Handler(thread.getLooper()));

            try {
                codec.configure(format, surface, null, 0);
                codec.start();
            } catch (RuntimeException e) { // there are few of them in a phone: one that refuses must not be kept
                codec.release();
                thread.quitSafely();

                throw e;
            }
        }

        /** From the first byte of the message, which says something else. */
        synchronized void put(byte[] message) {
            waiting.add(message);
            feed();
        }

        private void feed() {
            try {
                while (!gone && !waiting.isEmpty() && !free.isEmpty()) {
                    byte[] message = waiting.remove();
                    int from = speaker == null ? 2 : 1, i = free.remove();
                    ByteBuffer room = codec.getInputBuffer(i);

                    if (room == null || room.capacity() < message.length - from) {
                        codec.queueInputBuffer(i, 0, 0, 0, 0);
                        continue;
                    }
                    room.put(message, from, message.length - from);
                    codec.queueInputBuffer(i, 0, message.length - from, ++count * 1000, 0);
                }
            } catch (IllegalStateException e) { // Android took the decoder back: it says so with onError, but later
                Log.w(TAG, "no longer fed", e);
                gone = true;
            }
        }

        @Override
        public synchronized void onInputBufferAvailable(MediaCodec codec, int i) {
            free.add(i);
            feed();
        }

        @Override
        public void onOutputBufferAvailable(MediaCodec codec, int i, MediaCodec.BufferInfo about) {
            synchronized (this) {
                if (gone) {
                    return;
                }

                try {
                    if (speaker != null) {
                        ByteBuffer sound = codec.getOutputBuffer(i);

                        if (sound != null) {
                            speaker.write(sound, about.size, AudioTrack.WRITE_NON_BLOCKING); // rather a hole than a delay that stays
                        }
                    }
                    codec.releaseOutputBuffer(i, speaker == null);
                } catch (IllegalStateException e) {
                    Log.w(TAG, "no longer emptied", e);
                    gone = true;
                }
            }
        }

        @Override
        public void onError(MediaCodec codec, MediaCodec.CodecException e) {
            Log.w(TAG, "decoder", e);
            boolean first;

            synchronized (this) {
                first = !lost && speaker == null;
                gone = lost = true;
            }

            if (first) { // without its sound an application can still be used, not without its pictures
                broken.run();
            }
        }

        @Override
        public void onOutputFormatChanged(MediaCodec codec, MediaFormat format) {
        }

        void close() {
            synchronized (this) {
                gone = true;
            }

            try {
                codec.stop();
            } catch (IllegalStateException e) {
                Log.i(TAG, "stopped already");
            }
            codec.release();
            thread.quitSafely();

            if (speaker != null) {
                speaker.release();
            }
        }
    }

    private final Surface surface;
    private final Runnable broken;
    private Decoder pictures, sound;

    /** Broken is called when there will be no more pictures. */
    Film(Surface surface, Runnable broken) {
        this.surface = surface;
        this.broken = broken;
    }

    /** Fails when this phone has no decoder for pictures of that size. */
    synchronized void size(int width, int height) throws IOException {
        if (pictures != null) {
            pictures.close();
            pictures = null;
        }
        MediaFormat format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height);
        format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
        format.setInteger(MediaFormat.KEY_PRIORITY, 0);
        format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, Math.max(1 << 20, width * height));
        pictures = new Decoder(format, surface, null, broken);
    }

    synchronized void picture(byte[] message) {
        if (pictures != null) {
            pictures.put(message);
        }
    }

    synchronized void soundKind(byte[] message) throws IOException {
        if (sound != null) {
            sound.close();
        }
        MediaFormat format = MediaFormat.createAudioFormat(MediaFormat.MIMETYPE_AUDIO_AAC, 48_000, 2);
        format.setByteBuffer("csd-0", ByteBuffer.wrap(Arrays.copyOfRange(message, 1, message.length)));
        AudioTrack speaker = new AudioTrack.Builder()
                .setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build())
                .setAudioFormat(new AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(48_000).setChannelMask(AudioFormat.CHANNEL_OUT_STEREO).build())
                .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY).setBufferSizeInBytes(48_000 * 4 / 5).build();
        speaker.play();
        sound = new Decoder(format, null, speaker, broken);
    }

    synchronized void sound(byte[] message) {
        if (sound != null) {
            sound.put(message);
        }
    }

    synchronized void close() {
        if (pictures != null) {
            pictures.close();
        }

        if (sound != null) {
            sound.close();
        }
        pictures = sound = null;
    }
}
