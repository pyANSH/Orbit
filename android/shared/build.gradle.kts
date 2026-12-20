// SPDX-License-Identifier: GPL-3.0-or-later
plugins {
    alias(libs.plugins.android.library)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.serialization)
}

android {
    namespace = "dev.orbit.shared"
    compileSdk = 36
    defaultConfig {
        minSdk = 26
        consumerProguardFiles("consumer-rules.pro")
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin { jvmToolchain(17) }

dependencies {
    api(libs.serialization.json)
    api(libs.coroutines.android)
    testImplementation(kotlin("test"))
}

// The tests read the dashboard's shared feature list (agent/web/ui/src/lib/shared/features.json): a change to it
// reruns them instead of reusing an up-to-date result.
tasks.withType<Test>().configureEach {
    testLogging { exceptionFormat = org.gradle.api.tasks.testing.logging.TestExceptionFormat.FULL } // CI keeps no report: the log says why
    inputs.file(rootProject.file("../agent/web/ui/src/lib/shared/features.json")).withPathSensitivity(PathSensitivity.NONE)
}
