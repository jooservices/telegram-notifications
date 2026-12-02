import type { CSSProperties } from "react";
import MuiStack, { type StackProps } from "@mui/material/Stack";

interface Props extends StackProps {
  gap?: number;
  alignItems?: CSSProperties["alignItems"];
  justifyContent?: CSSProperties["justifyContent"];
  flexWrap?: CSSProperties["flexWrap"];
}

// MUI 9 dropped layout props on Stack; this keeps one short, typed way to write them for every page.
export function Stack({ gap, alignItems, justifyContent, flexWrap, sx, ...rest }: Props) {
  return <MuiStack sx={{ gap, alignItems, justifyContent, flexWrap, ...(sx as object) }} {...rest} />;
}
