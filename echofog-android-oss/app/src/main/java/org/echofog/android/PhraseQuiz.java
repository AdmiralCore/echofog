package org.echofog.android;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Random;

/**
 * Before a new account is made the user types a few words of the phrase just shown, so that a phrase
 * nobody wrote down does not become the only way back to the account.
 */
final class PhraseQuiz {
    static final int ASKED = 3;

    private final String[] words;
    private final int[] positions = new int[ASKED];

    PhraseQuiz(String[] words, Random random) {
        this.words = words.clone();
        List<Integer> all = new ArrayList<>();
        for (int i = 0; i < words.length; i++) {
            all.add(i);
        }
        Collections.shuffle(all, random);
        for (int i = 0; i < ASKED; i++) {
            positions[i] = all.get(i);
        }
        Arrays.sort(positions);
    }

    /** Which words are asked, counted from 0, ascending. */
    int[] positions() {
        return positions.clone();
    }

    /** Whether the typed words are the asked ones, in the order of positions(). */
    boolean passes(String[] typed) {
        if (typed.length != ASKED) {
            return false;
        }
        for (int i = 0; i < ASKED; i++) {
            if (typed[i] == null || !typed[i].trim().toLowerCase(Locale.ROOT).equals(words[positions[i]])) {
                return false;
            }
        }
        return true;
    }
}
