import type { ReactNode } from 'react';

interface FieldProps {
    label: string;
    htmlFor?: string;
    children: ReactNode;
}

// 表单字段：标签在上、控件在下。
export function Field({ label, htmlFor, children }: FieldProps) {
    return (
        <div className="field">
            {htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span className="field-label">{label}</span>}
            {children}
        </div>
    );
}

interface NumberFieldProps {
    id: string;
    label: string;
    value: string;
    min: number;
    max: number;
    step?: string;
    disabled: boolean;
    onChange: (value: string) => void;
}

export function NumberField({ id, label, value, min, max, step, disabled, onChange }: NumberFieldProps) {
    return (
        <Field label={label} htmlFor={id}>
            <input
                className="control"
                id={id}
                type="number"
                inputMode="decimal"
                value={value}
                min={min}
                max={max}
                step={step}
                disabled={disabled}
                onChange={(event) => onChange(event.target.value)}
            />
        </Field>
    );
}

interface SelectFieldProps<T extends string> {
    id: string;
    label: string;
    value: T;
    options: { value: T; label: string }[];
    disabled: boolean;
    onChange: (value: T) => void;
}

export function SelectField<T extends string>({ id, label, value, options, disabled, onChange }: SelectFieldProps<T>) {
    return (
        <Field label={label} htmlFor={id}>
            <select
                className="control"
                id={id}
                value={value}
                disabled={disabled}
                onChange={(event) => onChange(event.target.value as T)}
            >
                {options.map((option) => (
                    <option key={option.value} value={option.value}>
                        {option.label}
                    </option>
                ))}
            </select>
        </Field>
    );
}
