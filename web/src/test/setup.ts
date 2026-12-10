import "@testing-library/jest-dom/vitest";
import { configure } from "@testing-library/react";

// MUI transitions and coverage instrumentation make a loaded machine slow; wait longer before failing.
configure({ asyncUtilTimeout: 5000 });
