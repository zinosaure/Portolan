package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;

import org.junit.After;
import org.junit.Test;

import java.util.Locale;

public class ExitsTest {
    private final Locale before = Locale.getDefault();

    @After
    public void restore() {
        Locale.setDefault(before);
    }

    @Test
    public void countriesInTheLanguageOfThePhone() {
        Locale.setDefault(Locale.FRENCH);

        for (String[] one : new String[][]{{"Switzerland", "Suisse"}, {"switzerland", "Suisse"}, {"Czech Republic", "Tchéquie"}, {"Turkey", "Turquie"}, {"Russian Federation", "Russie"},
                {"Bosnia and Herzegovina", "Bosnie-Herzégovine"}, {"Korea", "Corée du Sud"}, {"Cote d'Ivoire", "Côte d’Ivoire"}, {"United Kingdom", "Royaume-Uni"},
                {"Secure Core", "Secure Core"}}) {
            assertEquals(one[1], Exits.named(one[0]));
        }
    }
}
