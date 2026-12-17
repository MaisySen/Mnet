#!/bin/sh
# Robolectric downloads each simulated Android release itself, at test time,
# once and without a second try. One "429 Too Many Requests" from the
# repository then fails a test that never ran. This fetches the releases the
# Android suites use through Maven first, waiting between tries.
# Best effort: a release still missing afterwards is left for Robolectric to
# fetch as before, so this script never fails the suite by itself.
set -eu
MVN=${MVN:-mvn}
REPO=${MNET_MAVEN_REPO:-$HOME/.m2/repository}
WAIT=${MNET_PREFETCH_WAIT:-15}
# Robolectric 4.18's jars for Android 7.0, 7.1, 8.0, 10, 11, 13 and 14: the
# releases named by @Config(sdk=...) under android/framework-tests.
for release in 7.0.0_r1-robolectric-r1-i7 7.1.0_r7-robolectric-r1-i7 8.0.0_r4-robolectric-r1-i7 \
    10-robolectric-5803371-i7 11-robolectric-6757853-i7 13-robolectric-9030017-i7 14-robolectric-10818077-i7; do
    [ -s "$REPO/org/robolectric/android-all-instrumented/$release/android-all-instrumented-$release.jar" ] && continue
    try=1
    until "$MVN" -B -q -Dmaven.repo.local="$REPO" org.apache.maven.plugins:maven-dependency-plugin:3.8.1:get \
        -Dartifact="org.robolectric:android-all-instrumented:$release" -Dtransitive=false; do
        if [ "$try" -ge 3 ]; then
            printf 'Android %s was not fetched ahead of the tests; Robolectric will try once more.\n' "$release"
            break
        fi
        sleep $((WAIT * try))
        try=$((try + 1))
    done
done
