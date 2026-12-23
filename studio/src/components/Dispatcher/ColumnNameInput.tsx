import { forwardRef, useId } from "react";

import { Input, type InputProps } from "@/components/ui/Input";

export interface ColumnNameInputProps extends Omit<InputProps, "list" | "autoComplete"> {
  /** Column names offered as suggestions. Typing any other name works as well. */
  names?: readonly string[];
}

/**
 * A plain text field for a column name with a native suggestion list
 * (`<datalist>`) tied to it. The list only helps: the text is the value, a
 * pick from the list is an ordinary change event, and with no names the field
 * has no list at all. `autocomplete="off"` keeps the browser's own history
 * list from mixing with the column names. It writes nothing itself: the
 * change event goes to the owner.
 */
export const ColumnNameInput = forwardRef<HTMLInputElement, ColumnNameInputProps>(
  function ColumnNameInput({ names = [], ...rest }, ref) {
    const listId = useId();
    const hasNames = names.length > 0;
    return (
      <>
        <Input ref={ref} autoComplete="off" list={hasNames ? listId : undefined} {...rest} />
        {hasNames && (
          <datalist id={listId}>
            {names.map((n) => (
              <option key={n} value={n} />
            ))}
          </datalist>
        )}
      </>
    );
  },
);
