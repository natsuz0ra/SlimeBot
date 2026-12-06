import React, { useEffect, useState } from "react";
import { Text } from "ink";
import { CLI_THEME } from "../utils/theme.js";

const FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"];
const FRAME_INTERVAL = 160;

export function Spinner(): React.ReactElement {
  const [frame, setFrame] = useState(0);
  useEffect(() => {
    const timer = setInterval(() => setFrame(current => (current + 1) % FRAMES.length), FRAME_INTERVAL);
    return () => clearInterval(timer);
  }, []);

  return (
    <Text bold color={CLI_THEME.toolRunning}>
      {FRAMES[frame]}
    </Text>
  );
}
