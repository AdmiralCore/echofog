package org.echofog.android;

/** The core words its refusals in Russian: a phone in another language says its own words instead. */
final class CoreText {
    private CoreText() {
    }

    static String shown(String text, boolean russian, String fallback) {
        if (text == null) {
            return fallback;
        }
        if (!russian) {
            for (int i = 0; i < text.length(); i++) {
                if (Character.UnicodeBlock.of(text.charAt(i)) == Character.UnicodeBlock.CYRILLIC) {
                    return fallback;
                }
            }
        }
        return text;
    }
}
