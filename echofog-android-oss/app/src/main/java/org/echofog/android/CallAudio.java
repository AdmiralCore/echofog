package org.echofog.android;

import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioDeviceCallback;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.os.Build;
import android.os.Handler;
import android.util.Log;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/** The audio of the phone during a call: the mode of a call, the focus and the device. Main thread only. */
final class CallAudio {
    private static final String TAG = "EchoFog";

    private final AudioManager audio;
    private final Handler main;
    private final AudioDeviceCallback devices = new AudioDeviceCallback() {
        @Override
        public void onAudioDevicesAdded(AudioDeviceInfo[] added) {
            route();
        }

        @Override
        public void onAudioDevicesRemoved(AudioDeviceInfo[] removed) {
            route();
        }
    };
    private AudioFocusRequest focus; // held while a call runs
    private int modeBefore;
    private boolean speakerBefore;
    private boolean speaker; // the user asked for the speaker in this call
    private AudioRoute.Kind now; // where the sound was sent

    CallAudio(Context context, Handler main) {
        this.audio = context.getSystemService(AudioManager.class);
        this.main = main;
    }

    @SuppressWarnings("deprecation") // the speakerphone switch is the only way before Android 12
    void start() {
        if (focus != null) {
            return;
        }
        modeBefore = audio.getMode();
        speakerBefore = audio.isSpeakerphoneOn();
        speaker = false;
        focus = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
                .setAudioAttributes(new AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build())
                .build();
        audio.requestAudioFocus(focus);
        audio.setMode(AudioManager.MODE_IN_COMMUNICATION);
        audio.registerAudioDeviceCallback(devices, main);
        route();
    }

    /** "bluetooth", "wired", "earpiece" or "speaker"; empty outside a call. */
    String current() {
        return focus == null || now == null ? "" : now.name().toLowerCase(Locale.ROOT);
    }

    /** The speaker, or back to the headset or earpiece. Only during a call. */
    void speaker(boolean on) {
        speaker = on;
        route();
    }

    @SuppressWarnings("deprecation")
    void stop() {
        if (focus == null) {
            return;
        }
        audio.unregisterAudioDeviceCallback(devices);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            audio.clearCommunicationDevice();
        } else {
            audio.setBluetoothScoOn(false);
            audio.stopBluetoothSco();
            audio.setSpeakerphoneOn(speakerBefore);
        }
        audio.setMode(modeBefore);
        audio.abandonAudioFocusRequest(focus);
        focus = null;
    }

    @SuppressWarnings("deprecation")
    private void route() {
        if (focus == null) {
            return;
        }
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                List<AudioDeviceInfo> can = audio.getAvailableCommunicationDevices();
                AudioRoute.Kind want = AudioRoute.pick(kinds(can), speaker);
                for (AudioDeviceInfo d : can) {
                    if (want != null && kind(d.getType()) == want) {
                        if (audio.setCommunicationDevice(d)) {
                            now = want;
                        }
                        return;
                    }
                }
                return;
            }
            List<AudioDeviceInfo> can = new ArrayList<>();
            for (AudioDeviceInfo d : audio.getDevices(AudioManager.GET_DEVICES_OUTPUTS)) {
                can.add(d);
            }
            AudioRoute.Kind want = AudioRoute.pick(kinds(can), speaker);
            now = want;
            if (want == AudioRoute.Kind.BLUETOOTH) {
                audio.setSpeakerphoneOn(false);
                audio.startBluetoothSco();
                audio.setBluetoothScoOn(true);
            } else {
                audio.setBluetoothScoOn(false);
                audio.stopBluetoothSco();
                audio.setSpeakerphoneOn(want == AudioRoute.Kind.SPEAKER);
            }
        } catch (RuntimeException e) {
            // a device that left meanwhile: the call goes on over what the system picked
            Log.w(TAG, "the sound was not moved: " + e.getClass().getSimpleName());
        }
    }

    private static List<AudioRoute.Kind> kinds(List<AudioDeviceInfo> devices) {
        List<AudioRoute.Kind> out = new ArrayList<>();
        for (AudioDeviceInfo d : devices) {
            AudioRoute.Kind k = kind(d.getType());
            if (k != null) {
                out.add(k);
            }
        }
        return out;
    }

    /** The numbers of the types of later Android versions are constants: older systems never name them. */
    @SuppressWarnings("InlinedApi")
    private static AudioRoute.Kind kind(int type) {
        switch (type) {
            case AudioDeviceInfo.TYPE_BLUETOOTH_SCO:
            case AudioDeviceInfo.TYPE_BLE_HEADSET:
                return AudioRoute.Kind.BLUETOOTH;
            case AudioDeviceInfo.TYPE_WIRED_HEADSET:
            case AudioDeviceInfo.TYPE_WIRED_HEADPHONES:
            case AudioDeviceInfo.TYPE_USB_HEADSET:
                return AudioRoute.Kind.WIRED;
            case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE:
                return AudioRoute.Kind.EARPIECE;
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER:
                return AudioRoute.Kind.SPEAKER;
            default:
                return null;
        }
    }
}
